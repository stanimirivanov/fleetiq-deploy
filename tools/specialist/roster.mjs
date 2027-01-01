import { createHash, randomUUID } from 'node:crypto';
import { lstatSync, realpathSync, writeFileSync } from 'node:fs';
import { dirname } from 'node:path';
import { DatabaseSync } from 'node:sqlite';

function requireEvidence(ok) {
  if (!ok) throw Error('Synthetic roster evidence unavailable');
}
function privateFile(path) {
  const stat = lstatSync(path);
  requireEvidence(
    realpathSync(path) === path &&
      stat.isFile() &&
      stat.nlink === 1 &&
      stat.uid === process.getuid() &&
      !(stat.mode & 0o077),
  );
  return stat.ino;
}
function connect(path, anchor) {
  const files = [path, anchor];
  const ids = files.map(privateFile);
  const db = new DatabaseSync(path);
  try {
    db.prepare('ATTACH DATABASE ? AS witness').run(anchor);
    // Use SQLite super-journal commits for the two files. Never use WAL here.
    db.exec(
      'PRAGMA busy_timeout=1000;PRAGMA main.synchronous=FULL;PRAGMA witness.synchronous=FULL;',
    );
    for (const schema of ['main', 'witness']) {
      requireEvidence(
        db.prepare('PRAGMA ' + schema + '.journal_mode').get().journal_mode ===
          'delete',
      );
    }
    return {
      db,
      verifyFiles: () =>
        files.forEach((f, i) => {
          requireEvidence(privateFile(f) === ids[i]);
        }),
    };
  } catch (error) {
    db.close();
    throw error;
  }
}
function transaction(connection, write, operation) {
  const { db, verifyFiles } = connection;
  verifyFiles();
  db.exec(write ? 'BEGIN IMMEDIATE' : 'BEGIN');
  try {
    const result = operation(db);
    verifyFiles();
    db.exec('COMMIT');
    return result;
  } catch (error) {
    db.exec('ROLLBACK');
    throw error;
  }
}
function snapshot(db) {
  const { instance, revision } = db
    .prepare('SELECT instance,revision FROM authority WHERE id=1')
    .get();
  const rows = db
    .prepare(
      'SELECT issuer,subject,viewer,revision,eligible FROM members ORDER BY issuer,subject',
    )
    .all();
  const digest = createHash('sha256')
    .update(JSON.stringify([instance, revision, rows]))
    .digest('hex');
  return { instance, revision, digest };
}
function checkpoint(db) {
  const { instance, revision, digest } = snapshot(db);
  db.prepare('INSERT OR REPLACE INTO witness.evidence VALUES(1,?,?,?)').run(
    instance,
    revision,
    digest,
  );
}
function checked(db) {
  const state = snapshot(db);
  const anchor = db.prepare('SELECT * FROM witness.evidence WHERE id=1').get();
  requireEvidence(
    anchor &&
      state.instance === anchor.instance &&
      Number.isSafeInteger(state.revision) &&
      state.revision === anchor.revision &&
      state.digest === anchor.digest,
  );
  return { instance: state.instance, revision: state.revision };
}
function text(value) {
  return (
    typeof value === 'string' &&
    value.length > 0 &&
    value.length <= 512 &&
    !value.includes('\0')
  );
}
function lookup(db, issuer, subject) {
  requireEvidence(text(issuer) && text(subject));
  return db
    .prepare('SELECT * FROM members WHERE issuer=? AND subject=?')
    .get(issuer, subject);
}

// Provision once under trusted test control. Opening an existing roster never seeds it.
export function createRoster(path, anchor, members) {
  requireEvidence(members.length > 0 && members.length <= 100);
  for (const file of [path, anchor]) {
    const dir = dirname(file);
    const stat = lstatSync(dir);
    requireEvidence(
      realpathSync(dir) === dir &&
        stat.isDirectory() &&
        stat.uid === process.getuid() &&
        !(stat.mode & 0o077),
    );
    writeFileSync(file, '', { flag: 'wx', mode: 0o600 });
  }
  const connection = connect(path, anchor);
  try {
    transaction(connection, true, (db) => {
      db.exec(`CREATE TABLE authority(id INTEGER PRIMARY KEY CHECK(id=1),instance TEXT NOT NULL,revision INTEGER NOT NULL) STRICT;
 CREATE TABLE members(issuer TEXT NOT NULL,subject TEXT NOT NULL,viewer TEXT NOT NULL UNIQUE,
 revision INTEGER NOT NULL,eligible INTEGER NOT NULL CHECK(eligible IN(0,1)),PRIMARY KEY(issuer,subject)) STRICT;
 CREATE TABLE witness.evidence(id INTEGER PRIMARY KEY CHECK(id=1),instance TEXT NOT NULL,revision INTEGER NOT NULL,digest TEXT NOT NULL) STRICT;`);
      db.prepare('INSERT INTO authority VALUES(1,?,1)').run(randomUUID());
      const insert = db.prepare('INSERT INTO members VALUES(?,?,?,1,1)');
      for (const { issuer, subject, viewer } of members) {
        requireEvidence(
          text(issuer) && text(subject) && text(viewer) && /^[a-z0-9-]+$/.test(viewer),
        );
        insert.run(issuer, subject, viewer);
      }
      checkpoint(db);
    });
  } finally {
    connection.db.close();
  }
  return openRoster(path, anchor);
}
export function openRoster(path, anchor) {
  const connection = connect(path, anchor);
  const read = (fn) => {
    try {
      return transaction(connection, false, (db) => fn(db, checked(db)));
    } catch {
      return null;
    }
  };
  const begin = () => read((_, state) => state);
  if (!begin()) {
    connection.db.close();
    throw Error('Cannot open synthetic roster');
  }
  function admit(start, issuer, subject) {
    return read((db, state) => {
      const member = lookup(db, issuer, subject);
      if (
        !member?.eligible ||
        start?.instance !== state.instance ||
        !Number.isSafeInteger(start.revision) ||
        start.revision > state.revision ||
        member.revision > start.revision
      )
        return null;
      return Object.freeze({
        issuer,
        subject,
        viewer: member.viewer,
        instance: state.instance,
        revision: member.revision,
      });
    });
  }
  return {
    begin,
    admit,
    current(binding) {
      const live = admit(binding, binding?.issuer, binding?.subject);
      return (
        live !== null &&
        live.revision === binding.revision &&
        live.viewer === binding.viewer
      );
    },
    set(issuer, subject, eligible) {
      transaction(connection, true, (db) => {
        checked(db);
        const member = lookup(db, issuer, subject);
        requireEvidence(member && typeof eligible === 'boolean');
        if (member.eligible === Number(eligible)) return;
        db.exec('UPDATE authority SET revision=revision+1');
        db.prepare(
          'UPDATE members SET revision=(SELECT revision FROM authority),eligible=? WHERE issuer=? AND subject=?',
        ).run(Number(eligible), issuer, subject);
        checkpoint(db);
      });
    },
    close() {
      connection.db.close();
    },
  };
}
