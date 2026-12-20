const escape = s => String(s).replaceAll('&', '&amp;').replaceAll('<', '&lt;')
  .replaceAll('>', '&gt;').replaceAll('"', '&quot;').replaceAll("'", '&#39;');
const location = c => `${c.source}:${c.from}${c.to === c.from ? '' : '–' + c.to}`;
const status = c => c.status === 'matched' ? 'Revision matches' :
  c.status === 'changed' ? 'Source changed · review' : 'Source unavailable · review';

export function tree(notes, selected) {
  const rows = selected ? notes.filter(n => n.id === selected) : notes;
  if (selected && !rows.length) throw new Error('Unknown note ID');
  const lines = ['Lazy Swarm · interpretations, not live activity'];
  for (const [i,n] of rows.entries()) {
    const last = i === rows.length - 1;
    const indent = last ? '   ' : '│  ';
    lines.push(`${last ? '└' : '├'}─ ${n.question}  [${n.id}]${n.review ? ' · REVIEW' : ''}`,
      `${indent}${n.interpretation}`);
    if (selected) {
      lines.push(`${indent}By ${n.author}`);
      for (const c of n.citations) {
        lines.push(`${indent}├─ ${c.role} · ${location(c)} · ${status(c)} · ${c.revision.slice(0,12)}`);
        if (c.quote) lines.push(`${indent}│  ${c.quote.replaceAll('\n', '\n' + indent + '│  ')}`);
      }
      lines.push(`${indent}├─ Limit: ${n.limit}`, `${indent}└─ Open: ${n.open}`);
    }
  }
  return lines.join('\n');
}

function responses(items, id) {
  const entries = items.filter(c => c.id === id);
  if (!entries.length) return '';
  return `<section class="responses"><strong>Private contributions · not conclusions</strong>${entries.map(c => `
    <div class="response${c.replyTo ? ' reply' : ''}" id="item-${c.key}">
      <b>${c.kind}</b> · ${escape(c.origin)} · ${c.state === 'pending' ? 'Awaiting review' : 'Kept privately'}
      ${c.review ? '<mark>Review changes</mark>' : ''}
      ${c.replyTo ? `<a href="#item-${c.replyTo}">Reply to ${c.replyTo.slice(0,8)}</a>` : ''}
      <p>${escape(c.text)}</p>
      ${c.citations.map(ref => `<details><summary>${status(ref)} · <code>${escape(location(ref))}</code></summary>
        ${ref.quote ? `<blockquote>${escape(ref.quote)}</blockquote>` : '<p>Passage withheld.</p>'}
      </details>`).join('')}
      <small>Key <code>${c.key}</code></small>
    </div>`).join('')}</section>`;
}

export function page({notes, impacted}, items) {
  const cards = notes.map((n, i) => {
    const evidence = n.citations.map(c => {
      const related = impacted(c.source).filter(id => id !== n.id).map(id => {
        const other = notes.find(note => note.id === id);
        return `<a href="#${id}">${escape(other.question)}</a>`;
      });
      return `<details${c.status !== 'matched' ? ' open' : ''}>
        <summary><b>${c.role}</b> <code>${escape(location(c))}</code></summary>
        <small>${status(c)} · cited SHA-256 ${c.revision.slice(0,12)}${c.current ? ' → ' + c.current.slice(0,12) : ''}</small>
        ${c.quote ? `<blockquote>${escape(c.quote)}</blockquote>` : '<p>Passage withheld. Check the source before relying on this interpretation.</p>'}
        ${related.length ? `<p class="also">Also cited by ${related.join(' · ')}</p>` : ''}
      </details>`;
    });
    return `<article id="${n.id}">
      <div class="label">${String(i+1).padStart(2,'0')} &nbsp; / &nbsp; ${escape(n.id)} ${n.review ? '<mark>Review sources</mark>' : ''}</div>
      <h2>${escape(n.question)}</h2><p class="answer">${escape(n.interpretation)}</p>
      <small>Interpretation by ${escape(n.author)}</small>
      <div class="evidence">${evidence.join('')}</div>
      <p><strong>Limit</strong>${escape(n.limit)}</p>
      ${items ? responses(items, n.id) : ''}
      <p class="open"><strong>Open question</strong>${escape(n.open)}</p>
    </article>`;
  });
  return `<!doctype html><html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'">
<title>Lazy Swarm · Evidence notebook</title>
<style>
*{box-sizing:border-box}body{margin:0;background:#f4f3ec;color:#193731;font:16px/1.55 system-ui,sans-serif}
main{max-width:1130px;display:grid;grid-template-columns:260px minmax(0,1fr);gap:44px;margin:auto;padding:54px 30px}
aside{align-self:start;position:sticky;top:48px}h1,h2,.answer{font-family:Georgia,serif;font-weight:400;line-height:1.16}
h1{font-size:42px;margin:12px 0}h2{font-size:clamp(28px,4vw,36px);margin:12px 0 16px;letter-spacing:-.025em}
.answer{font-size:22px;line-height:1.4;margin:0 0 6px}a{color:#10665a;text-underline-offset:4px}a:hover{color:#95401f}
.label,b,strong{letter-spacing:.1em;text-transform:uppercase;font-size:12px;font-weight:650;color:#186657}
nav{margin:24px 0;padding-left:17px;border-left:1px solid #aac2b8}nav a{display:block;position:relative;padding:8px 0;font-weight:550;text-decoration:none}
nav a:before{content:'';position:absolute;left:-22px;top:17px;background:#277665;border-radius:50%;height:9px;width:9px}
article{background:#fffefa;padding:32px 38px;border:1px solid #d6ddd4;border-radius:14px;scroll-margin:20px;margin-bottom:26px;overflow-wrap:anywhere}
article:target{border-color:#237a68;box-shadow:0 0 0 2px #237a6822}small,aside p{color:#566a62;font-size:14px}
.evidence{margin:24px 0;border-bottom:1px solid #dce5dc}details{border-top:1px solid #dce5dc;padding:10px 0}summary{cursor:pointer;color:#285d51}summary:hover{text-decoration:underline}b{margin-right:6px}code{font-size:13px;color:#425650}
blockquote{white-space:pre-wrap;margin:12px 0 14px;padding:4px 16px;border-left:3px solid #5b9988;font:14px/1.55 ui-monospace,monospace}
.also{font-size:14px}strong{display:block;margin-bottom:4px}.open{border-radius:8px;padding:15px 20px;background:#edf5ee;margin-bottom:0}mark{color:#7a361d;background:#fde4c6;padding:4px 8px}
.responses{border-left:3px solid #ac6532;padding-left:16px;margin:20px 0}.response{margin:12px 0;padding:14px;background:#fcf5e8;border-radius:8px}.reply{margin-left:18px;border-left:2px solid #ac6532}.response:target{outline:2px solid #ac6532}.response p{margin:8px 0}
@media(max-width:800px){main{display:block;padding:18px 12px}aside{position:static;padding:0 10px 10px}article{padding:22px 18px}code{display:block}}
</style></head><body><main><aside><div class="label">${items ? 'Private review · unpublished' : 'Evidence notebook'}</div><h1>Lazy Swarm</h1>
<p>Choose a question. Expand a source to read the exact lines behind an interpretation.</p>
<nav>${notes.map(n => `<a href="#${n.id}">${escape(n.question)}${n.review ? ' · Review' : ''}</a>`).join('')}</nav>
${items ? '<p>Private review only. Keeping a response does not approve it or change the original.</p>' : ''}
<p>Local snapshot · not live activity.<br>Rebuild to check for changes.</p></aside><section>${cards.join('')}</section></main></body></html>`;
}
