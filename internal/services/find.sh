# No textconv, regex interpolation, index writes or model invocation.
export LC_ALL=C
set -e
{
    /usr/bin/git --no-pager -c color.grep=false grep --untracked --exclude-standard --no-textconv -InFi -e "${QUERY%% *}" -- 'knowledge/*.md' ':(glob).agents/skills/*/SKILL.md' || test "$?" = 1
    echo :done
} | /usr/bin/awk '
BEGIN { n=split(tolower(ENVIRON["QUERY"]),word," ") }
/^:done$/ { done=1; next }
count<5 && match($0,/:[0-9]+:/) {
    file=substr($0,1,RSTART-1)
    if (file in seen || length(file)>160) next
    text=substr($0,RSTART+RLENGTH); line=tolower(text)
    for (i=1;i<=n;i++) if (!index(line,word[i])) next
    seen[file]=1; count++
    start=index(line,word[1])-48; if (start<1) start=1
    print substr($0,1,RSTART+RLENGTH-2), (start>1?"...":"") substr(text,start,200) (length(text)>=start+200?"...":"")
}
END { if (!done) exit 1 }
'
