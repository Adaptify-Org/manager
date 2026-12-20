"""Offline terminal mock. Fictitious data only, no Manager, model, network or disk state."""
import argparse

HEADER = '''Board  /  #42  Keep work running                                   OPEN

Now      r2  Recover after a machine reboot.      No checks shown for r2.
Success      Ungranted jobs stay queued. No worker starts.
Earlier  r1  Survive a terminal disconnect.       Findings disagree.
          Steward   PASS on detach · arrived after r2 · applies to r1
          Harness   FAIL on detach · second attempt interrupted
                    Effect unknown. No retry scheduled.'''

HELP = '''Type a line to preview it. /send simulates confirmation. Nothing leaves this demo.
/to edda  /to steward  /note  /ask harness  /leave edda  /quit
Switching keeps drafts separate. /leave simulates a change after review.'''


class Work:
    def __init__(self):
        self.available = {'edda', 'harness'}
        self.route = ('to', 'steward')
        self.drafts = {self.route: 'Does that settle it?'}
        self.review = None

    def audience(self):
        kind, name = self.route
        if kind == 'note':
            return 'Shared note · Everyone on this Board can read · Starts nobody'
        if kind == 'ask':
            return ('Shared request · Everyone on this Board can read\n'
                    f'Ask {name.title()} · At most 1 Board-only turn within 15 min · No shell')
        return (f'Private · To {name.title()} · Not posted to the Board\n'
                'On send: 1 Board-only reply · No shell · No other Actor starts')

    def can_send(self):
        return self.route[0] == 'note' or self.route[1] in self.available

    def screen(self):
        kind, name = self.route
        if not self.can_send():
            mode = 'Private' if kind == 'to' else 'Shared request'
            label = f'{mode} · {name.title()} unavailable · Draft only · Nobody receives or runs'
        else:
            label = self.audience()
        draft = self.drafts.get(self.route, '')
        people = ' · '.join(x.title() for x in sorted(self.available)) or 'none'
        summary = HEADER + '\nPeople   Steward left · Edda joined · Available now: ' + people
        ready = self.review == (self.route, draft) and self.can_send()
        return summary + '\n\n' + label + '\n> ' + draft + ('\nPreview only · /send to confirm' if ready else '')

    def enter(self, text):
        if text == '/send':
            draft = self.drafts.get(self.route, '')
            if not self.can_send() or not draft or self.review != (self.route, draft):
                return 'Not sent. Review an available destination first. Draft kept.'
            self.review = None
            del self.drafts[self.route]
            return 'Simulated confirmation only:\n' + self.audience()
        self.review = None
        if text == '/note':
            self.route = ('note', '')
        elif text.startswith('/'):
            action, _, name = text[1:].partition(' ')
            if name not in {'edda', 'steward', 'harness'} or action not in {'to', 'ask', 'leave'}:
                return HELP
            if action == 'leave':
                self.available.discard(name)
            else:
                self.route = (action, name)
        elif text.strip() and text.isprintable():
            self.drafts[self.route] = text
            if self.can_send():
                self.review = (self.route, text)
        return self.screen()


def cases():
    work = Work()
    yield work.screen()
    for cmd in ('/to edda', 'Does that settle it?', '/leave edda', '/note',
                'No reboot test yet.', '/ask harness', 'Do the shared logs rule out worker starts for ungranted jobs?'):
        screen = work.enter(cmd)
        if cmd not in ('/to edda', '/ask harness', '/note'):
            yield screen


def check():
    if not __debug__:
        raise SystemExit('Run without -O')
    w = Work()
    assert w.enter('/send').startswith('Not sent')
    assert 'Does that settle it?' not in w.enter('/to edda')
    w.enter('For Edda only')
    assert 'For Edda only' not in w.enter('/note')
    assert w.enter('/send').startswith('Not sent')
    w.enter('Note for the Board')
    assert 'Starts nobody' in w.enter('/send')
    assert 'For Edda only' in w.enter('/to edda')
    assert w.enter('/send').startswith('Not sent')
    w.enter('Explicit new draft')
    assert 'Explicit new draft' in w.enter('/leave edda')
    assert w.enter('/send').startswith('Not sent')
    assert 'Explicit new draft' not in w.enter('/ask harness')
    w.enter('Check r2')
    assert 'At most 1' in w.enter('/send')
    assert w.enter('/send').startswith('Not sent')
    assert 'Does that settle it?' in w.enter('/to steward')
    print('PASS: mock draft isolation, changed recipient, passive note, one confirmation')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument('--check', action='store_true')
    modes.add_argument('--demo', action='store_true')
    args = parser.parse_args()
    if args.check:
        check()
    elif args.demo:
        print('OFFLINE MOCK · scripted screens · no actions\n\n' + '\n\n----\n\n'.join(cases()))
    else:
        w = Work()
        print('OFFLINE MOCK · sample data only · drafts disappear on exit\n' + HELP + '\n\n' + w.screen())
        while True:
            try:
                line = input('demo > ')
            except (EOFError, KeyboardInterrupt):
                break
            if line == '/quit':
                break
            print('\n' + w.enter(line))
