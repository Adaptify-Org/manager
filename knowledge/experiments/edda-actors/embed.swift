import Foundation
import NaturalLanguage
struct Trial: Decodable { let docs: [[String]]; let queries: [String] }
let input = try JSONDecoder().decode(Trial.self,from:FileHandle.standardInput.readDataToEndOfFile())
guard let model = NLEmbedding.sentenceEmbedding(for:.english) else {fatalError("English sentence embeddings unavailable")}
func vector(_ text: String) -> [Double] {
 guard let v = model.vector(for:text) else {fatalError("missing vector")}
 let norm = sqrt(v.reduce(0){$0+$1*$1});return v.map{$0/norm}
}
let docs = input.docs.map{$0.map(vector)}
let ranks = input.queries.map { text in
 let q = vector(text)
 let scores = docs.map { passages in passages.map { p in zip(p,q).reduce(0.0){$0+$1.0*$1.1} }.max()! }
 return scores.indices.sorted{scores[$0]==scores[$1] ? $0<$1 : scores[$0]>scores[$1]}
}
FileHandle.standardOutput.write(try JSONEncoder().encode(ranks))
