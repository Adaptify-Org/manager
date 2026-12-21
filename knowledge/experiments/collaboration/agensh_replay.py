"""Count anonymous post routes and board writes in one pinned public replay.

Usage: python3 agensh_replay.py /path/to/replay.html
Reads a local file only. Does not execute JavaScript or contact any service.
"""
import argparse
from collections import Counter, defaultdict
import hashlib
import json
from pathlib import Path
from statistics import median


REPLAY_SHA256 = '4543d032af90a885c0356f46c96005d1f7b394cc440fc9dac3e366deec1ddbd0'


def measure(path):
    raw = path.read_bytes()
    if hashlib.sha256(raw).hexdigest() != REPLAY_SHA256:
        raise ValueError('Replay changed. Review the schema and provenance before comparing.')
    text = raw.decode('utf-8')
    marker = 'const DATA='
    data, _ = json.JSONDecoder().raw_decode(text, text.index(marker) + len(marker))
    n = data['run']['agentCount']
    chat = data['production']['communications']
    board = data['production']['board']
    routes, incoming = Counter(), Counter()
    contacts = defaultdict(set)
    for event in chat['events']:
        src, dst = event['agent'], event['target']
        kind, count = event['route'], event['count']
        if count < 1 or not 0 <= src < n:
            raise ValueError('Invalid event')
        routes[kind] += count  # Rows aggregate multiple posts, not one row per message.
        if (kind, event['targetKind']) == ('direct', 'agent'):
            if src == dst or not 0 <= dst < n:
                raise ValueError('Unexpected direct target')
            incoming[dst] += count
            contacts[src].add(dst)
            contacts[dst].add(src)
        elif (kind, event['targetKind']) != ('shared', 'channel'):
            raise ValueError('Unknown route')
    writes = Counter(record['type'] for record in board['records'])
    coverage = chat['coverage']
    if (len(data['agents']) != n or sum(routes.values()) != coverage['successfulPosts']
            or routes['direct'] != coverage['directPosts'] or routes['shared'] != coverage['channelPosts']
            or sum(writes.values()) != board['coverage']['successfulWrites']):
        raise ValueError('Counts disagree with replay metadata')
    return {
        'agents': n,
        'successful_posts': sum(routes.values()),
        'direct': routes['direct'],
        'shared_or_unresolved': routes['shared'],
        'direct_pct': round(100 * routes['direct'] / sum(routes.values()), 2),
        'median_incoming_direct': median(incoming[i] for i in range(n)),
        'median_distinct_contacts_either_direction': median(len(contacts[i]) for i in range(n)),
        'busiest_10_target_pct': round(100 * sum(c for _, c in incoming.most_common(10)) / routes['direct'], 2),
        'successful_board_writes': sum(writes.values()),
        'board_types': dict(writes),
        'claim_or_fail_pct': round(100 * (writes['CLAIM'] + writes['FAIL']) / sum(writes.values()), 2),
    }


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('replay', type=Path)
    print(json.dumps(measure(parser.parse_args().replay), indent=2))
