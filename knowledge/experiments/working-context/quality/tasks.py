"""Frozen inputs, visible examples, private assertions and reference implementations."""
from dataclasses import dataclass

@dataclass(frozen=True)
class Task:
    request: str
    source: str
    public: tuple
    private: tuple
    reference: str

TASKS = {
    'overlay': Task(
        'Fix overlay(base, patch) for nested settings. Match string and symbol keys by spelling at all depths and keep the existing key type when matched. Keep new keys as supplied. nil deletes a key, including inside newly added hashes. false and zero are values. Merge only two hashes, otherwise replace; arrays are values. Return an independent result (no shared mutable strings, arrays or hashes with either input). Hash inputs have no duplicate spellings. Do not normalize keys or delete nils inside arrays.',
        '''def overlay(base, patch)
  base.merge(patch) { |_, old, value| old.is_a?(Hash) ? old.merge(value) : value }.compact
end
''',
        ('overlay({a: 1}, {"a"=>false}) == {a:false}', 'overlay({a: {b:1}}, {a: {b:nil}}) == {a:{}}'),
        ('overlay({"a"=>{b: {"c"=>1}}},{a:{"b"=>{c:nil,d:0}}}) == {"a"=>{b:{d:0}}}',
         'overlay({a:1},{"a"=>{b:nil,c:1}}) == {a:{c:1}}',
         'overlay({x:{a:1}},{x:false}) == {x:false}',
         'overlay({}, {a:[{b:nil},nil]}) == {a:[{b:nil},nil]}',
         'begin; b={x:["a"],y:{v:"b"}}; r=overlay(b,{}); r[:x][0]<<"c"; r[:y][:v]<<"d"; b=={x:["a"],y:{v:"b"}}; end',
         'begin; p={"z"=>[{s:"x"}]}; r=overlay({},p); r["z"][0][:s]<<"!"; p=={"z"=>[{s:"x"}]};end'),
        '''def overlay(base,patch)
  result=Marshal.load(Marshal.dump(base))
  patch.each do |k,v|
    key=result.keys.find{|old|old.to_s==k.to_s} || k
    if v.nil?; result.delete(key)
    elsif v.is_a?(Hash); result[key]=overlay(result[key].is_a?(Hash) ? result[key] : {},v)
    else; result[key]=Marshal.load(Marshal.dump(v)); end
  end
  result
end
'''),
    'ranges': Task(
        'Fix gaps(window, busy, minimum=1). Return the maximal free half-open intervals in ascending order, clipped to window. Discard zero and reversed busy intervals, ignore busy time outside, and never mutate inputs. Only include positive gaps at least minimum long. Empty or reversed windows have no gaps. Times can be fractional or negative. No rounding.',
        '''def gaps(window, busy, minimum=1)
  left, right = window
  out=[]
  busy.sort!.each do |a,b|
    out << [left,a] if a-left > minimum
    left=b
  end
  out << [left,right] if right-left > minimum
  out
end
''',
        ('gaps([0,5],[[1,4]]) == [[0,1],[4,5]]','gaps([0,5],[[1,4],[2,3]]) == [[0,1],[4,5]]'),
        ('gaps([0,10], [[-5,-2],[15,17],[2,2],[9,4]]) == [[0,10]]',
         'gaps([-5,5], [[-10,-4],[-1,1],[3,10]],2) == [[-4,-1],[1,3]]',
         'gaps([0,4],[[0,1],[1,3],[3,4]],0)==[]',
         'gaps([5,2],[[8,9]])==[] && gaps([1,1],[],0)==[]',
         'gaps([0,2.5],[[0.5,2]],0.5)==[[0,0.5],[2,2.5]]',
         'gaps([0,7].freeze,[[4,5].freeze,[2,3].freeze].freeze)==[[0,2],[3,4],[5,7]]'),
        '''def gaps(window,busy,minimum=1)
  x,y=window; out=[]
  busy.sort.each do |l,r|
    next unless l<r && r>x && l<y
    out<<[x,l] if x<l && l-x>=minimum
    x=[x,r].max
  end
  out<<[x,y] if y>x && y-x>=minimum
  out
end
'''),
    'ledger': Task(
        'Fix balances(events). Each event has :id, :rev (integer), :account and :amount (integer) or :deleted true. For each id only its highest revision counts; last input wins on ties. A winning deletion removes that id, but later higher revisions can restore it. The winning account can differ from earlier ones. Return account totals including zero totals if at least one active id contributes. Preserve inputs and consume a one-shot Enumerable only once.',
        '''def balances(events)
  totals=Hash.new(0)
  events.each { |e| totals[e[:account]] += e[:amount] unless e[:deleted] }
  totals
end
''',
        ('balances([{id:1,rev:1,account:"A",amount:4},{id:1,rev:2,account:"A",amount:2}]) == {"A"=>2}',),
        ('balances([{id:1,rev:2,deleted:true},{id:1,rev:1,account: :a,amount:7}])=={}',
         'balances([{id:1,rev:1,account: :a,amount:7},{id:1,rev:1,account: :b,amount:-3}])=={b:-3}',
         'balances([{id:1,rev:-4,account: :a,amount:7},{id:2,rev:-5,account: :a,amount:-7}])=={a:0}',
         'balances([{id:1,rev:2,deleted:true},{id:1,rev:3,account: :a,amount:0}])=={a:0}',
         'balances([{id:1,rev:2,account: :a,amount:1},{id:1,rev:2,deleted:true}])=={}',
         'begin; n=0; e=Enumerator.new{|y|n+=1; y<<{id:"1",rev:1,account: :a,amount:2}.freeze; y<<{id:1,rev:1,account: :b,amount:3}.freeze}; balances(e)=={a:2,b:3} && n==1;end'),
        '''def balances(events)
  rows={};result=Hash.new(0)
  events.each{|e|prior=rows[e[:id]];rows[e[:id]]=e if !prior || e[:rev]>=prior[:rev]}
  rows.each_value{|e|result[e[:account]]+=e[:amount] unless e[:deleted]}
  result
end
'''),
    'paging': Task(
        'Implement page(rows, cursor, size) for rows [score,id]. Scores are integers, ids unique case-sensitive strings. Sort by descending score then ascending id. Cursor is nil or a [score,id] pair; resume strictly after that key even if its row has disappeared. Return [rows_on_page, next_cursor]; next_cursor is the last returned key only if more rows exist, otherwise nil. size must be a positive Integer (raise ArgumentError otherwise). Do not mutate input.',
        '''def page(rows, cursor, size)
  items=rows.sort.reverse
  items=items.drop(items.index(cursor)+1) if cursor
  picked=items.take(size)
  [picked,picked.last]
end
''',
        ('page([[5,"a"],[5,"b"]],nil,1)==[[[5,"a"]],[5,"a"]]',),
        ('page([[5,"a"],[5,"c"],[3,"b"]],[5,"b"],1)==[[[5,"c"]],[5,"c"]]',
         'page([[2,"z"],[3,"b"]],[4,"z"],2)==[[[3,"b"],[2,"z"]],nil]',
         'page([[3,"b"]],[2,"z"],9)==[[],nil]',
         'page([[2,"a"],[2,"Z"],[2,"A"]].freeze,[2,"A"],2)==[[[2,"Z"],[2,"a"]],nil]',
         'page([[-1,"a"],[-2,"a2"]],[-1,"a"],1)==[[[-2,"a2"]],nil]',
         '[0,-1,nil,1.0,"1"].all?{|s| begin;page([],nil,s);false;rescue ArgumentError;true;end}'),
        '''def page(rows,cursor,size)
  raise ArgumentError unless Integer===size && size>0
  a=rows.sort_by{|s,i|[-s,i]}.select{|s,i|!cursor || s<cursor[0] || (s==cursor[0]&&i>cursor[1])}
  p=a.take(size); [p,a.length>size ? p.last : nil]
end
'''),
    'stream': Task(
        'Fix each_line(chunks) to yield complete lines from an Enumerable of strings. LF, CR and CRLF each delimit one line, including across chunk boundaries and empty chunks. Preserve empty lines, but no extra line after a terminal delimiter. Yield any nonempty final fragment. Without a block return an Enumerator. It must stream: yield a line as soon as its delimiter arrives, even for CR at a chunk end. Never read more when the consumer stops. Preserve Unicode and inputs.',
        '''def each_line(chunks)
  chunks.to_a.join.split(/\\r?\\n/).each { |line| yield line }
end
''',
        ('each_line(["a\\rb\\n"]).to_a==["a","b"]',),
        ('each_line(["a\\r","","\\nb\\r","\\rc"]).to_a==["a","b","","c"]',
         'each_line(["\\n\\n\\r\\n"]).to_a==["","",""]',
         'each_line(["","" ]).to_a==[] && each_line(["x\\n"]).to_a==["x"]',
         'each_line(["hé".freeze,"llo\\n🌱".freeze].freeze).to_a==["héllo","🌱"]',
         'begin; e=Enumerator.new{|y|y<<"ready\\r";raise "read too far"};each_line(e).first=="ready";end',
         'begin; e=Enumerator.new{|y|y<<"a\\nb\\n";raise "read too far"};each_line(e).take(2)==["a","b"];end'),
        '''def each_line(chunks)
  return enum_for(__method__,chunks) unless block_given?
  buf=""; skip=false
  chunks.each{|chunk|chunk.each_char{|ch|
    if skip && ch=="\\n"; skip=false;next;end
    skip=ch=="\\r"
    if skip||ch=="\\n";yield buf;buf="";else;buf<<ch;end
  }}
  yield buf unless buf.empty?
end
'''),
    'allocation': Task(
        'Fix split_cents(total, weights) to allocate integer cents proportionally using largest remainders. Each weight is a nonnegative Integer, total is an Integer and can be negative. First allocate the magnitude, breaking equal fractional remainders in favor of lower indices, then apply the sign. Must be exact even above 2**53. Reject invalid types, negative weights, an empty array or zero total weight with ArgumentError. Do not modify the array.',
        '''def split_cents(total, weights)
  weights.map { |w| (total * w.to_f / weights.sum).round }
end
''',
        ('split_cents(2,[1,1,1])==[1,1,0]',),
        ('split_cents(-5,[1,1,1])==[-2,-2,-1]',
         'split_cents(0,[0,3,4].freeze)==[0,0,0]',
         'split_cents(3,[0,1,2,2])==[0,1,1,1]',
         'split_cents(2**62+1,[1,1])==[2**61+1,2**61]',
         'split_cents(1,[2**54,2**54+1])==[0,1]',
         '[[1,[]],[2,[0]],[1,[1,-1,2]],[3,[1.0,1]],[1.0,[1]],[1,nil],[1,"bad"]].all?{|t,w|begin;split_cents(t,w);false;rescue ArgumentError;true;end}'),
        '''def split_cents(total,weights)
  raise ArgumentError unless Integer===total && Array===weights && weights.all?{|w|Integer===w && w>=0} && weights.sum>0
  n=weights.sum; parts=weights.map{|w|(total.abs*w).divmod(n)}; out=parts.map(&:first)
  out.each_index.sort_by{|i|[-parts[i].last,i]}.take(total.abs-out.sum).each{|i|out[i]+=1}
  out.map{|v|total<0 ? -v : v}
end
'''),
}
