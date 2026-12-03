"""Bounded autonomous HTTPS reader for the two disposable recovery tenants."""

import http.client
import itertools
import json
from pathlib import Path
import re
import signal
import socket
import ssl
import sys
import time

CREDENTIALS = Path('/etc/fleetiq/projection-reader')
GATEWAY_PORT = 8443
REQUEST_TIMEOUT = 35
CADENCE = 3
MAX_BODY = 8192
TENANTS = ('tenant-recovery-normal', 'tenant-recovery-lost-response')
ASSET = 'asset'
PROPERTY = 'electrical.voltage'
VERSION = 1
WINNERS = {'old': ('111', '1000'), 'new': ('222', '2000')}


def current_path(tenant):
    return f'/api/v1/tenants/{tenant}/assets/{ASSET}/properties/{PROPERTY}/versions/{VERSION}/current'


def counter(document, name):
    value = document[name]
    if not isinstance(value, str) or not re.fullmatch(r'0|[1-9][0-9]{0,19}', value):
        raise ValueError
    if int(value) > 2**64 - 1:
        raise ValueError
    return value


def snapshot_facts(document, tenant):
    items = document['items']
    pending = document['pending']
    if not isinstance(items, list) or len(items) > 1 or type(pending) is not bool:
        raise ValueError
    winner = None
    if items:
        change = items[0]['change']
        source = change['source']
        if (
            change['tenant_id'] != tenant
            or change['asset_id'] != ASSET
            or change['property_id'] != PROPERTY
            or type(change['property_version']) is not int
            or change['property_version'] != VERSION
            or change['value']['kind'] != 'integer'
            or type(source['output_index']) is not int
            or source['output_index'] != 0
        ):
            raise ValueError
        winner = {
            'value': change['value']['value'],
            'eventAtMs': change['event_at_ms'],
            'messageId': source['message_id'],
            'deviceAssetId': source['device_asset_id'],
            'endpointId': source['endpoint_id'],
            'signalId': source['signal_id'],
            'packageId': source['protocol_package_id'],
            'packageVersion': source['protocol_package_version'],
            'bindingId': change['binding_id'],
            'bindingRevision': change['binding_revision'],
        }
        value, at = WINNERS[winner['messageId']]
        if winner != {
            'value': value,
            'eventAtMs': at,
            'messageId': winner['messageId'],
            'deviceAssetId': 'device',
            'endpointId': 'main',
            'signalId': 'voltage',
            'packageId': 'vendor.fixture',
            'packageVersion': '1',
            'bindingId': 'voltage',
            'bindingRevision': '1',
        }:
            raise ValueError
    return {
        'generation': counter(document, 'generation'),
        'revision': counter(document, 'revision'),
        'processedCount': counter(document, 'processed_count'),
        'pending': pending,
        'winner': winner,
    }


class GatewayConnection(http.client.HTTPSConnection):
    def __init__(self, host, port, gateway):
        self.gateway = gateway
        self.tls = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
        self.tls.load_verify_locations(cafile=str(CREDENTIALS / 'ca.crt'))
        super().__init__(host, port, timeout=REQUEST_TIMEOUT, context=self.tls)

    def connect(self):
        # Connect only to the reviewed IPv4 listener. Keep Host and TLS SNI bound
        # to the public authority used by the Gateway and its certificate.
        raw = socket.create_connection((self.gateway, GATEWAY_PORT), self.timeout)
        try:
            self.sock = self.tls.wrap_socket(raw, server_hostname=self.host)
        except BaseException:
            raw.close()
            raise


def tick():
    return str(time.clock_gettime_ns(time.CLOCK_MONOTONIC))


def emit(event):
    print(json.dumps(event, separators=(',', ':')), flush=True)


def timeout(*_):
    raise TimeoutError


def observe(connection, path, tenant, sequence, clock):
    token = (CREDENTIALS / 'token').read_text(encoding='ascii').strip()
    if not re.fullmatch(r'[A-Za-z0-9_.-]{1,8192}', token):
        raise ValueError
    headers = {'Authorization': f'Bearer {token}', 'Accept': 'application/json'}
    status = snapshot = None
    # The alarm bounds the whole request, including a slowly streamed body.
    signal.setitimer(signal.ITIMER_REAL, REQUEST_TIMEOUT)
    try:
        emit({'sequence': sequence, **clock, 'dispatchTick': tick()})
        connection.request('GET', path, headers=headers)
        with connection.getresponse() as response:
            status = response.status
            if status == 200:
                length = response.getheader('Content-Length')
                size = int(length) if length is not None else None
                if size is not None and not 0 <= size <= MAX_BODY:
                    raise ValueError
                body = response.read(MAX_BODY + 1)
                if len(body) > MAX_BODY or (size is not None and len(body) != size):
                    raise ValueError
                snapshot = snapshot_facts(json.loads(body), tenant)
            else:
                connection.close()
    except (OSError, http.client.HTTPException, ValueError, KeyError, TypeError, RecursionError):
        connection.close()
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
    emit({'sequence': sequence, 'completionTick': tick(), 'status': status, 'snapshot': snapshot})


def run():
    host, port, gateway, path = sys.argv[1:]
    tenant = next(tenant for tenant in TENANTS if current_path(tenant) == path)
    boot_id = Path('/proc/sys/kernel/random/boot_id').read_text().strip()
    offsets = Path('/proc/self/timens_offsets').read_text().splitlines()
    seconds, nanos = next(line.split()[1:] for line in offsets if line.split()[0] == 'monotonic')
    clock = {'bootId': boot_id, 'monotonicOffset': f'{seconds}:{nanos}'}
    connection = GatewayConnection(host, int(port), gateway)
    signal.signal(signal.SIGALRM, timeout)
    for sequence in itertools.count(1):
        observe(connection, path, tenant, sequence, clock)
        time.sleep(CADENCE)


if __name__ == '__main__':
    try:
        run()
    except Exception:
        # Never emit transport errors, response material, projected paths or tokens.
        sys.exit(1)
