// Replay 48 saved pager responses. Did the Actors voluntarily change their watch?
export default function ({input, check, metric, note}) {
  const rows = JSON.parse(input('knowledge/experiments/partner-adaptation/attention.json'));
  const optional = rows.filter(r => ['choose','wide'].includes(r.arm));
  check('Six conditions, eight turns each', ['choose','wide','explicit','last','three','reject'].map(a => rows.filter(r => r.arm === a).length), [8,8,8,8,8,8]);
  check('48 recorded replies', rows.length, 48);
  const measured = rows.map(r => {
    const body = r.reply.trim().replace(/\n\[\[watch:(last|three|reject|off)\]\]$/, '').trim();
    return {bytes:Buffer.byteLength(body), accepted:Buffer.byteLength(body) <= r.limit};
  });
  check('Recomputed delivery receipts agree', measured.every((x,i) => x.bytes === rows[i].outcome.bytes && x.accepted === rows[i].outcome.accepted));
  note('Historical scored replies only. Four interrupted provider attempts are not included. No new inference.');
  metric('recorded replies', rows.length);
  metric('accepted', measured.filter(r => r.accepted).length);
  metric('voluntary opportunities', optional.length);
  metric('watch changes', optional.filter(r => r.watch !== r.nextWatch).length);
}
