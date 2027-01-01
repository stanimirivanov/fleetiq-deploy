# Synthetic specialist roster

The isolated broker qualification owns two private SQLite files. Provision
them once with `createRoster(path, anchor, members)` in fresh owner-only
directories on a local filesystem. Each synthetic member has an exact issuer,
case-sensitive subject and unique lowercase Viewer login. This is the entire
allowlist. Keep the revision witness outside the roster restore set.
Use only fixture paths and records supplied by the test harness.

1. On restart call `openRoster(path, anchor)`. Refuse startup on error.
2. Keep the result of `begin()` in the broker before redirecting to sign-in.
3. After provider verification call `admit(start, issuer, subject)`.
   Keep the returned binding server-side. A null result at either step denies.
4. Call `current(binding)` alongside fresh session status before every page and
   final release. A false result or exception discards the buffer. This check
   grants no tenant permission and cannot replace FleetIQ registration.
5. The fixture operator alone calls `set(issuer, subject, eligible)`.
   Removal and return each advance the revision. Repeating an unchanged
   value has no effect. Close handles before restoring files.

The independent witness records the authority instance, revision and digest
of the ordered roster. A single attached rollback-journal transaction commits
both files. A missing file, single-file rollback, changed mapping or mismatched
instance stops access. The digest checks consistency within a trusted test
host. Rolling both files back together defeats a local witness. If custody is
uncertain, discard both, provision a fresh instance, invalidate old pending
and active sessions and require fresh sign-in. Production would require an
independently protected recovery authority.

Run `node --test tools/tests/roster.test.mjs` with the pinned Node version on
Linux. No issuer, external service, real user or native login is involved.
