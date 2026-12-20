"""Probe selected pinned statements, not either product. No checkout or model needed."""
import argparse
from contextlib import closing
import hashlib
from pathlib import Path
import sqlite3
import urllib.request

RV = 'murray17/rovai-ai/6f499664b2d6a9e5eea01eada991c705e286b7c1/'
KD = 'kdlbs/kandev/c3b72fdf3729d2e56e8b7367b60ffa31220ae113/apps/backend/internal/'


def lines(url, expected, start, end, cache):
    if cache:
        data = (cache / url).read_bytes()
    else:
        with urllib.request.urlopen('https://raw.githubusercontent.com/' + url, timeout=15) as page:
            data = page.read(512 * 1024)
    if hashlib.sha256(data).hexdigest() != expected:
        raise ValueError('Source mismatch: ' + url)
    return '\n'.join(data.decode().splitlines()[start - 1:end])


def rovai(db, cache):
    schema = lines(RV+'crates/rovai-core/src/mission_schema.sql',
                   'd1c44adbce80f1a54e1dff2215619844ad2db1264123e4a45a50951f8bb5530f', 4, 17, cache)
    db.executescript("PRAGMA foreign_keys=ON; CREATE TABLE camp(id TEXT PRIMARY KEY); INSERT INTO camp VALUES ('thread');")
    db.execute(schema)
    insert = """INSERT INTO mission(id,number,camp_id,title,description,status,created_at,updated_at)
                VALUES (?,?,'thread','Test','Observe','not_started','t0','t0')"""
    db.execute(insert, ('m1', 1))
    try:
        db.execute(insert, ('m2', 2))
    except sqlite3.IntegrityError as exc:
        assert 'mission.camp_id' in str(exc), exc
    else:
        raise AssertionError('duplicate thread accepted')
    db.execute('DELETE FROM camp')
    assert db.execute('SELECT count(*) FROM mission').fetchone() == (0,)
    print('Rovai schema: second mission for one thread refused; parent deletion removed mission with foreign keys on')


def kandev(db, cache):
    lookup = lines(KD+'db/runner_projection.go',
                   'fa449faadf7d2aaf3392014b412f56bd033d3f0e02a328345c61eda4c1b9d4c2', 23, 35, cache)
    lookup = lookup.split('`', 1)[1].rsplit('`', 1)[0].replace('` + alias + `', 't')
    query = lines(KD+'office/repository/sqlite/comments.go',
                  'adf2854c773090b15a9549cdffa23f12f92ae8639f0b47b8ab9951860862c864', 74, 88, cache)
    query = query.replace('`+assigneeExpr+`', lookup)
    db.executescript("""
        CREATE TABLE tasks(id,workflow_step_id);
        CREATE TABLE workflow_steps(id,agent_profile_id);
        CREATE TABLE workflow_step_participants(id,step_id,task_id,role,agent_profile_id,position,created_at);
        CREATE TABLE task_sessions(id,task_id,agent_profile_id);
        CREATE TABLE task_comments(id PRIMARY KEY,task_id,author_type,author_id,body,source,reply_channel_id,
                                   target_agent_profile_id,target_session_id,dispatch_state,created_at);
        INSERT INTO tasks VALUES ('work','step');
        INSERT INTO workflow_step_participants VALUES (1,'step','work','runner','A',1,0);
        INSERT INTO task_sessions VALUES ('s','work','A'),('other','unrelated','A');
    """)

    def send(key, session='s'):
        args = (key,'work','user','me','Does that settle it?','','','A',session,'t0',
                'A','work','A',session,session,'work','A','A')
        return db.execute(query, args).rowcount

    assert send('first') == 1
    assert send('first') == 0
    assert send('second') == 1  # Same text is a new human decision.
    assert send('wrong-task', 'other') == 0
    db.execute("UPDATE task_sessions SET agent_profile_id='B' WHERE id='s'")
    assert send('stale-session') == 0
    db.execute("UPDATE task_sessions SET agent_profile_id='A' WHERE id='s'")
    db.execute("UPDATE workflow_step_participants SET agent_profile_id='B'")
    assert send('moved') == 0
    assert db.execute('SELECT id,target_agent_profile_id,dispatch_state FROM task_comments ORDER BY id').fetchall() == [
        ('first','A','pending'), ('second','A','pending')]
    print('Kandev insert: same ID added zero rows; same text with a new ID added one; wrong task, changed session owner and reassignment added zero')


if __name__ == '__main__':
    if not __debug__:
        raise SystemExit('Run without -O: assertions are the probe')
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--cache', type=Path, help='optional offline root matching raw.githubusercontent.com paths')
    cache = parser.parse_args().cache
    print('SQLite', sqlite3.sqlite_version)
    for probe in (rovai, kandev):
        with closing(sqlite3.connect(':memory:')) as db:
            probe(db, cache)
