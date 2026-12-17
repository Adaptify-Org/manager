# Run only through the development shell, with a validated literal scope.
# Emit bounded navigation hints, not file bodies, verdicts or test results.
export LC_ALL=C
set -e
scan() {
    /usr/bin/git --no-pager -c color.grep=false grep --untracked --exclude-standard --no-textconv -InE "$@" || test "$?" = 1
}
set -- ":(literal)$scope" ":(glob)$scope.*" ":(glob)${scope}_test.*" ':!knowledge'
{
    /usr/bin/git ls-files --cached --others --exclude-standard -- "$@"
    echo :tags
    scan '^[[:space:]/*#-]*(Satisfies|Verifies):|^import[[:space:]]|^[[:space:]]*\)|^[[:space:]]+([a-zA-Z0-9_.]+[[:space:]]+)?"' -- "$@"
    echo :tests
    scan '^[[:space:]/*#-]*Verifies:' -- ':!knowledge'
    echo :spec
    if test -d knowledge/spec; then
        scan '^[[:space:]#*-]*[FSR][0-9]' -- 'knowledge/spec/*.md'
    fi
    echo :why
    scan -e '^Related:' -e '[FSR][0-9]' -e "$(printf '%s' "$scope" | /usr/bin/sed 's/\./[.]/g')" -- 'knowledge/*.md' ':!knowledge/spec' ':(glob).agents/skills/*/SKILL.md'
    echo :done
} | /usr/bin/awk -v scope="$scope" '
BEGIN {
    links[scope]=1
    gsub(/[.]/,"[.]",scope)
    path="(^|[^A-Za-z0-9_-])" scope "([^A-Za-z0-9_-]|$)"
}
function emit(kind, line) {
    if (++count[kind] <= 3) print kind, substr(line,1,240) (length(line)>240 ? "..." : "")
    else if (count[kind] == 4) print kind, "..."
}
function related(text,    n,words,i) {
    n=split(text,words,/[^A-Za-z0-9.]+/)
    for (i=1;i<=n;i++) {
        sub(/[.]$/, "", words[i])
        if (words[i] in ids) return 1
    }
    return 0
}
/^:(tags|tests|spec|why|done)$/ { section=$0; next }
section=="" { links[$0]=1; emit("files",$0); next }
!match($0,/:[0-9]+:/) { next }
{
    text=substr($0,RSTART+RLENGTH)
    file=substr($0,1,RSTART-1)
    site=substr($0,1,RSTART+RLENGTH-2)
}
section==":tags" {
    # Only ordinary single imports and quoted lines within a Go import block.
    if (file ~ /[.]go$/ && text ~ /^import[[:space:]]+[(]/) { importing=file; next }
    if (text ~ /^[[:space:]]*[)]/) { importing=""; next }
    if (text !~ /^[[:space:]\/*#-]*(Satisfies|Verifies):/) {
        if (file ~ /[.]go$/ && (text ~ /^import[[:space:]]/ || importing==file)) {
            sub(/^import[[:space:]]+/,"",text)
            if (text ~ /^[[:space:]]*([A-Za-z0-9_.]+[[:space:]]+)?"[^" ]+"/) {
                split(text, pkg, /"/); links[pkg[2]]=1
            }
        }
        next
    }
    sub(/^.*(Satisfies|Verifies):/,"",text)
    n=split(text,tag,/[^A-Za-z0-9.]+/)
    for(i=1;i<=n;i++) {
        sub(/[.]$/,"",tag[i])
        if(tag[i] ~ /^[FSR][0-9]+([.][0-9]+)*$/) ids[tag[i]]=1
    }
}
section==":tests" && related(text) { emit("tests",site) }
section==":spec" {
    sub(/^[[:space:]#*-]*/,"",text)
    split(text,words,/[[:space:]]+/)
    if(words[1] in ids) emit("should",site " " text)
}
section==":why" {
    if (text ~ /^Related:[[:space:]]/) {
        n=split(text,ref,/[[:space:]]+/)
        for (i=2;i<=n;i++) {
            if ((ref[i] in links || ref[i] in ids) && !(file in seen) && length(file)<=160 && leads<2) {
                print "related",file; seen[file]=1; leads++
            }
        }
        next
    }
    if (file ~ /^([.]agents\/skills|knowledge\/techniques)\//) next
    if (related(text) || text ~ path) emit("why",site " " text)
}
END { if (section!=":done") exit 1 }
'
