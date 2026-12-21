"""One synthetic turn in a temporary Freehand session. No tools or project files."""
import json
from pathlib import Path
import sys
from unittest.mock import patch

from freehand import session
from freehand.runtime.agent import Agent


class TextOnly(Agent):
    @property
    def tools(self):
        return []

    def tool_bash(self, *args, **kwargs):
        raise RuntimeError('unexpected shell request')


def main():
    model, step = sys.argv[1:]
    root = Path.cwd()
    run = root / 'sessions'
    if int(step) == 1:
        with patch.object(session, 'sessions_dir', return_value=run):
            directory = session.create(root, interactive=True, project=False, overrides={
                'provider': 'openai-responses', 'model': model, 'reasoning_effort': 'medium',
                'retry_budget_s': 10,
            })
    else:
        directory, = run.iterdir()
    agent = TextOnly(directory)
    agent.log_to_stderr = False
    resumed = agent.start()
    if resumed != (int(step) > 1) or agent.cfg['model'] != model or agent.cfg['reasoning_effort'] != 'medium':
        raise RuntimeError('session mismatch')
    previous = agent.meta.copy()
    status, reply = agent.submit(sys.stdin.read())
    if status not in ('done', 'replied') or agent.meta['tool_calls'] or agent.meta['model_calls'] != int(step):
        raise RuntimeError('unexpected Freehand status: ' + status)
    tokens = {field: agent.meta[key] - previous[key] for field, key in
              [('input', 'input_tokens'), ('cache_read', 'cached_tokens'), ('output', 'output_tokens')]}
    print(json.dumps({'reply': reply, 'tokens': tokens}))


if __name__ == '__main__':
    main()
