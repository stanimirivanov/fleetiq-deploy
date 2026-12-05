"""Bounded subprocess and off-cluster custody for recovery on Operations Linux."""

from contextlib import contextmanager
import fcntl
import json
import math
import os
from pathlib import Path
import secrets
import select
import signal
import stat
import time


MAX_PRIVATE_RECORD_BYTES = 65_536


class _TwoPrivateLinks(PermissionError):
    """The file could still have its temporary link from create-only publication."""


def remaining(deadline):
    seconds = (deadline - time.monotonic_ns()) / 1_000_000_000
    if seconds <= 0:
        raise TimeoutError("Recovery deadline exceeded")
    return seconds


@contextmanager
def trusted_parent(path):
    """Anchor a path without traversing links or untrusted writable directories."""
    path = Path(path)
    if path.anchor != "/" or len(path.parts) < 3 or ".." in path.parts:
        raise ValueError("An absolute Operations custody path is required")
    flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW
    directory = os.open("/", flags)
    try:
        for component in path.parts[1:-1]:
            child = os.open(component, flags, dir_fd=directory)
            os.close(directory)
            directory = child
            info = os.fstat(directory)
            sticky = info.st_uid == 0 and info.st_mode & stat.S_ISVTX
            if info.st_uid not in {0, os.geteuid()} or (info.st_mode & 0o022 and not sticky):
                raise PermissionError("Untrusted Operations custody directory")
        if os.fstat(directory).st_mode & 0o022:
            raise PermissionError("Private files require an Operations-controlled parent")
        yield directory
    finally:
        os.close(directory)


@contextmanager
def locked_parent(path):
    with trusted_parent(path) as directory:
        fcntl.flock(directory, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield directory


@contextmanager
def locked_capture(path):
    """Serialize configure and cursor replay without locking the verdict directory."""
    with trusted_parent(path) as directory:
        name = f".{Path(path).name}.lock"
        try:
            descriptor = os.open(
                name, os.O_CREAT | os.O_EXCL | os.O_RDONLY | os.O_NOFOLLOW, 0o600, dir_fd=directory,
            )
        except FileExistsError:
            descriptor = open_private(name, directory, maximum=0)
        try:
            fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
            yield directory
        finally:
            os.close(descriptor)


def open_private(path, directory, *, maximum=MAX_PRIVATE_RECORD_BYTES):
    descriptor = os.open(
        Path(path).name, os.O_RDONLY | os.O_NONBLOCK | os.O_NOFOLLOW, dir_fd=directory,
    )
    try:
        info = os.fstat(descriptor)
        if (
            not stat.S_ISREG(info.st_mode) or info.st_nlink not in (1, 2)
            or info.st_uid not in (0, os.geteuid()) or info.st_mode & 0o7077
            or info.st_size > maximum
        ):
            raise PermissionError("Untrusted private recovery file")
        if info.st_nlink == 2:
            raise _TwoPrivateLinks("Untrusted private recovery file")
        return descriptor
    except BaseException:
        os.close(descriptor)
        raise


def unique_pairs(pairs):
    value = dict(pairs)
    if len(value) != len(pairs):
        raise ValueError("Ambiguous private recovery metadata")
    return value


def decode_record(payload):
    value = json.loads(payload, object_pairs_hook=unique_pairs)
    if type(value) is not dict:
        raise ValueError("Expected a private recovery record")
    return value


def read_private_bytes(path, *, directory=None):
    """Read the exact bounded bytes of a file under Operations custody."""
    if directory is None:
        with trusted_parent(path) as parent:
            return read_private_bytes(path, directory=parent)
    with os.fdopen(open_private(path, directory), "rb") as stream:
        content = stream.read(MAX_PRIVATE_RECORD_BYTES + 1)
    if len(content) > MAX_PRIVATE_RECORD_BYTES:
        raise ValueError("Private recovery record exceeds its bound")
    return content


def read_private(path, *, directory=None, publication_deadline=None):
    """Optionally wait briefly for a concurrent create to detach its temporary link."""
    if publication_deadline is not None:
        publication_deadline = min(publication_deadline, time.monotonic_ns() + 250_000_000)
    while True:
        try:
            return decode_record(read_private_bytes(path, directory=directory))
        except _TwoPrivateLinks:
            if publication_deadline is None:
                raise
            wait = (publication_deadline - time.monotonic_ns()) / 1_000_000_000
            if wait <= 0:
                raise
            time.sleep(min(0.01, wait))


def write_private(path, record, *, directory=None, create=False, gid=None, before_publish=None):
    if directory is None:
        with trusted_parent(path) as parent:
            return write_private(
                path, record, directory=parent, create=create, gid=gid, before_publish=before_publish,
            )
    content = json.dumps(record, separators=(",", ":"), allow_nan=False).encode() + b"\n"
    if len(content) > MAX_PRIVATE_RECORD_BYTES:
        raise ValueError("Private recovery record exceeds its bound")
    temporary = f".recovery-{secrets.token_hex(16)}"
    descriptor = os.open(
        temporary, os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_WRONLY, 0o600, dir_fd=directory,
    )
    leaf = Path(path).name
    try:
        with os.fdopen(descriptor, "wb") as stream:
            stream.write(content)
            if gid is not None:
                os.fchown(stream.fileno(), -1, gid)
                os.fchmod(stream.fileno(), 0o640)
            stream.flush()
            os.fsync(stream.fileno())
        if before_publish is not None:
            before_publish()
        if create:
            os.link(temporary, leaf, src_dir_fd=directory, dst_dir_fd=directory, follow_symlinks=False)
            os.unlink(temporary, dir_fd=directory)
        else:
            os.replace(temporary, leaf, src_dir_fd=directory, dst_dir_fd=directory)
        os.fsync(directory)
    finally:
        try:
            os.unlink(temporary, dir_fd=directory)
        except FileNotFoundError:
            pass


class BoundedChild:
    def __init__(self, pid, stdout):
        self.pid = pid
        self.stdout = stdout
        self.status = None

    def poll(self):
        if self.status is None:
            pid, outcome = os.waitpid(self.pid, os.WNOHANG)
            if pid:
                self.status = os.waitstatus_to_exitcode(outcome)
        return self.status

    def wait(self, deadline):
        while (status := self.poll()) is None:
            time.sleep(min(0.01, remaining(deadline)))
        remaining(deadline)
        return status

    def chunk(self, size, deadline, *, check=True):
        poller = select.poll()
        poller.register(self.stdout, select.POLLIN | select.POLLERR | select.POLLHUP | select.POLLNVAL)
        if not poller.poll(math.ceil(remaining(deadline) * 1000)):
            raise TimeoutError("Recovery subprocess exceeded its deadline")
        content = os.read(self.stdout, min(65_536, size))
        if not content and self.wait(deadline) != 0 and check:
            raise OSError("Recovery subprocess did not complete successfully")
        remaining(deadline)
        return content

    def output(self, maximum, deadline, *, check=True):
        result = bytearray()
        while len(result) <= maximum:
            chunk = self.chunk(maximum + 1 - len(result), deadline, check=check)
            if not chunk:
                return bytes(result)
            result.extend(chunk)
        raise ValueError("Recovery subprocess exceeded its output bound")

    def terminate(self, *, session):
        # The provider uses GNU timeout, which places its child in a second
        # process group. Both groups still belong to the same owned session.
        def signal_children(sig):
            if session:
                for entry in os.scandir("/proc"):
                    if not entry.name.isdecimal():
                        continue
                    pid = int(entry.name)
                    try:
                        fd = os.pidfd_open(pid)
                        try:
                            if os.getsid(pid) == self.pid:
                                signal.pidfd_send_signal(fd, sig)
                        finally:
                            os.close(fd)
                    except (ProcessLookupError, PermissionError):
                        pass
            else:
                try:
                    os.killpg(self.pid, sig)
                except ProcessLookupError:
                    pass

        if session and self.poll() is None:
            signal_children(signal.SIGTERM)
            try:
                self.wait(time.monotonic_ns() + 200_000_000)
            except TimeoutError:
                pass
        if session or self.poll() is None:
            signal_children(signal.SIGKILL)
        if self.poll() is None:
            self.wait(time.monotonic_ns() + 50_000_000)


@contextmanager
def bounded_child(argv, deadline, *, descriptors=(), provider=False, capture_diagnostics=False):
    """Use a separate process session and keep command output private."""
    remaining(deadline)
    with open(os.devnull, "rb+") as null:
        stdout, output = os.pipe2(os.O_CLOEXEC)
        passed = []
        try:
            actions = [
                (os.POSIX_SPAWN_CLOSE, stdout),
                (os.POSIX_SPAWN_DUP2, null.fileno(), 0),
                (os.POSIX_SPAWN_DUP2, output, 1),
                (os.POSIX_SPAWN_DUP2, output if capture_diagnostics else null.fileno(), 2),
            ]
            for source, target in descriptors:
                duplicate = fcntl.fcntl(source, fcntl.F_DUPFD_CLOEXEC, 10)
                passed.append(duplicate)
                actions.append((os.POSIX_SPAWN_DUP2, duplicate, target))
            process = BoundedChild(os.posix_spawnp(
                argv[0], argv, os.environ, file_actions=actions, setsid=True,
            ), stdout)
        except BaseException:
            os.close(stdout)
            raise
        finally:
            os.close(output)
            for descriptor in passed:
                os.close(descriptor)
        try:
            yield process
        finally:
            os.close(stdout)
            process.terminate(session=provider)


def bounded_output(argv, maximum, deadline, *, descriptors=()):
    with bounded_child(argv, deadline, descriptors=descriptors) as process:
        return process.output(maximum, deadline)
