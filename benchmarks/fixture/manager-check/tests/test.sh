#!/bin/bash
reward=0
if [ "$(cat /tmp/answer)" = 'manager-ok' ]; then reward=1; fi
echo "$reward" > /logs/verifier/reward.txt
