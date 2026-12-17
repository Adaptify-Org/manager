package loop

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SARTHAK2511/GoHand/internal/jsonx"
	"github.com/SARTHAK2511/GoHand/internal/providers/common"
	"github.com/SARTHAK2511/GoHand/internal/pyx"
	"github.com/SARTHAK2511/GoHand/internal/textutil"
)

// nowFn is the clock (time.time()); tests replace it.
var nowFn = func() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func now() float64 { return nowFn() }

func sha(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

func typeName(v any) string { return common.TypeName(v) }

// pyRound is round(x, nd): correctly rounded, ties to even on the exact binary value.
func pyRound(x float64, nd int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	f, err := strconv.ParseFloat(strconv.FormatFloat(x, 'f', nd, 64), 64)
	if err != nil {
		return x
	}
	return f
}

// fmtF is f"{x:.{nd}f}".
func fmtF(x float64, nd int) string { return strconv.FormatFloat(x, 'f', nd, 64) }

// fmtG is f"{x:g}".
func fmtG(x float64) string { return strconv.FormatFloat(x, 'g', 6, 64) }

// commas is f"{n:,}".
func commas(n int64) string {
	neg := n < 0
	s := strconv.FormatInt(n, 10)
	if neg {
		s = s[1:]
	}
	var b []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			b = append(b, ',')
		}
		b = append(b, c)
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

// asInt is int(v) for a JSON value (bool, int, float, numeric string); a failure is Python's exception.
func asInt(v any) (int64, error) {
	n, err := pyx.Int(v)
	if err != nil {
		return 0, err
	}
	return pyx.ClampInt64(n), nil
}

func asFloat(v any) (float64, error) { return pyx.Float(v) }

func obj(kv ...any) *jsonx.Object { return jsonx.Obj(kv...) }

func asObj(v any) (*jsonx.Object, bool) { o, ok := v.(*jsonx.Object); return o, ok }

func get(o *jsonx.Object, k string) any {
	if o == nil {
		return nil
	}
	v, _ := o.Get(k)
	return v
}

func truthy(v any) bool { return pyx.Truthy(v) }

func str(v any) string { return pyx.Str(v) }

func copyObj(o *jsonx.Object) *jsonx.Object {
	n := jsonx.NewObject()
	o.Each(func(k string, v any) bool { n.Set(k, v); return true })
	return n
}

// readJSON is read_json(path, default): a missing file is the default; other failures are Python's exceptions.
func readJSON(path string, def any) (any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return def, nil
		}
		return nil, err
	}
	return jsonx.UnmarshalBytes(raw)
}

// writeJSON is write_json: indent=1, ensure_ascii=False, trailing newline, written through <path>.tmp.
func writeJSON(path string, data any) ([]byte, error) {
	s, err := jsonx.Marshal(data, jsonx.Indent1)
	if err != nil {
		return nil, err
	}
	raw := []byte(s + "\n")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o666); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		return nil, err
	}
	return raw, nil
}

func dumpsASCII(v any) string { return jsonx.MustMarshal(v, jsonx.Default) }
func dumpsU(v any) string     { return jsonx.MustMarshal(v, jsonx.NoASCII) }

// pyJSONError rewrites a jsonx error message into json.JSONDecodeError's wording for the text that was parsed.
var jsonErrRe = regexp.MustCompile(`^jsonx: (.*): char (\d+)$`)

func pyJSONError(err error, text string) string {
	m := jsonErrRe.FindStringSubmatch(err.Error())
	if m == nil {
		return err.Error()
	}
	pos, _ := strconv.Atoi(m[2])
	if pos > len(text) {
		pos = len(text)
	}
	chars := len([]rune(text[:pos]))
	line := strings.Count(text[:pos], "\n") + 1
	col := chars + 1
	if i := strings.LastIndex(text[:pos], "\n"); i >= 0 {
		col = len([]rune(text[i+1:pos])) + 1
	}
	return fmt.Sprintf("%s: line %d column %d (char %d)", m[1], line, col, chars)
}

func isJSONError(err error) bool {
	var de *jsonx.DecodeError
	return err != nil && (strings.HasPrefix(err.Error(), "jsonx:") || errors.As(err, &de))
}

// getUser is getpass.getuser().
func getUser() string {
	for _, k := range []string{"LOGNAME", "USER", "LNAME", "USERNAME"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	if u, err := user.LookupId(strconv.Itoa(os.Getuid())); err == nil && u.Username != "" {
		return u.Username
	}
	return "the current user"
}

// pathNorm is str(Path(s)): empty and "." components dropped.
func pathNorm(p string) string {
	if p == "" {
		return "."
	}
	abs := strings.HasPrefix(p, "/")
	var parts []string
	for _, c := range strings.Split(p, "/") {
		if c != "" && c != "." {
			parts = append(parts, c)
		}
	}
	s := strings.Join(parts, "/")
	if abs {
		return "/" + s
	}
	if s == "" {
		return "."
	}
	return s
}

func pathName(p string) string { return filepath.Base(p) }

// ---- images --------------------------------------------------------------------------------------------------- //

// ImagePart is image_part(): an input_image part for data, or nil when it is not png/jpeg/gif/webp.
func ImagePart(data []byte) *jsonx.Object {
	mime := common.ImageMime(data)
	if mime == "" {
		return nil
	}
	return obj("type", "input_image", "image_url", "data:"+mime+";base64,"+base64.StdEncoding.EncodeToString(data), "detail", "auto")
}

// ImagePayload is image_payload(part).
func ImagePayload(part *jsonx.Object) string {
	if get(part, "type") == "image" {
		src, _ := get(part, "source").(*jsonx.Object)
		if src == nil {
			src = jsonx.NewObject()
		}
		if v := get(src, "data"); truthy(v) {
			return str(v)
		}
		if v := get(src, "url"); truthy(v) {
			return str(v)
		}
		return ""
	}
	url := get(part, "image_url")
	if o, ok := url.(*jsonx.Object); ok {
		url = get(o, "url")
	}
	if truthy(url) {
		return str(url)
	}
	return ""
}

// ImageSize is image_size(payload): {"kb", "w"?, "h"?}.
func ImageSize(payload string) *jsonx.Object {
	b64 := payload
	if strings.HasPrefix(payload, "data:") {
		if i := strings.Index(payload, "base64,"); i >= 0 {
			b64 = payload[i+len("base64,"):]
		} else {
			b64 = payload // Python: split()[1] would raise IndexError; unreachable for real images
		}
	}
	n := textutil.Len(b64)
	out := obj("kb", int64(n*3/4/1024))
	cut := textutil.Prefix(b64, 87_384)
	pad := (4 - len([]rune(cut))%4) % 4
	head, ok := b64decode(cut + strings.Repeat("=", pad))
	if !ok {
		return out
	}
	switch {
	case len(head) >= 24 && string(head[:8]) == "\x89PNG\r\n\x1a\n":
		out.Set("w", be(head[16:20]))
		out.Set("h", be(head[20:24]))
	case len(head) >= 6 && (string(head[:6]) == "GIF87a" || string(head[:6]) == "GIF89a"):
		out.Set("w", le(sl(head, 6, 8)))
		out.Set("h", le(sl(head, 8, 10)))
	case len(head) >= 3 && string(head[:3]) == "\xff\xd8\xff":
		i := 2
		for i+9 < len(head) && head[i] == 0xFF {
			marker, length := head[i+1], int(be(head[i+2:i+4]))
			if marker >= 0xC0 && marker <= 0xCF && marker != 0xC4 && marker != 0xC8 && marker != 0xCC {
				out.Set("h", be(head[i+5:i+7]))
				out.Set("w", be(head[i+7:i+9]))
				break
			}
			i += 2 + length
		}
	}
	return out
}

// b64decode is base64.b64decode(s) for an already padded string: characters outside the alphabet are skipped and
// decoding stops at the first padding; ok false is binascii.Error (a lone trailing data character).
func b64decode(s string) ([]byte, bool) {
	var clean []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '=' {
			break
		}
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' {
			clean = append(clean, c)
		}
	}
	if len(clean)%4 == 1 {
		return nil, false
	}
	b, err := base64.RawStdEncoding.DecodeString(string(clean))
	if err != nil {
		// non-zero trailing bits: Python ignores them
		b, err = base64.RawStdEncoding.Strict().DecodeString(string(clean))
		if err != nil {
			full := len(clean) / 4 * 4
			b, _ = base64.RawStdEncoding.DecodeString(string(clean[:full]))
			rest := clean[full:]
			if len(rest) >= 2 {
				var v uint32
				for _, c := range rest {
					v = v<<6 | uint32(strings.IndexByte(b64alpha, c))
				}
				v <<= uint(6 * (4 - len(rest)))
				b = append(b, byte(v>>16))
				if len(rest) == 3 {
					b = append(b, byte(v>>8))
				}
			}
		}
	}
	return b, true
}

const b64alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

func be(b []byte) int64 {
	var n int64
	for _, c := range b {
		n = n<<8 | int64(c)
	}
	return n
}

func le(b []byte) int64 {
	var n int64
	for i := len(b) - 1; i >= 0; i-- {
		n = n<<8 | int64(b[i])
	}
	return n
}

func sl(b []byte, i, j int) []byte {
	if i > len(b) {
		i = len(b)
	}
	if j > len(b) {
		j = len(b)
	}
	return b[i:j]
}

// ---- transcript size / edits ------------------------------------------------------------------------------------ //

// ImageTokensEst is a rough per-image figure for the display's estimate (not billed, not sent).
const ImageTokensEst = 1500

func stripImages(v any, images *int64) any {
	switch x := v.(type) {
	case *jsonx.Object:
		if t, _ := x.Get("type"); t == "input_image" || t == "image" || t == "image_url" {
			*images++
			return obj("type", t)
		}
		o := jsonx.NewObject()
		x.Each(func(k string, e any) bool { o.Set(k, stripImages(e, images)); return true })
		return o
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = stripImages(e, images)
		}
		return out
	}
	return v
}

// TextSize is text_size(): (JSON characters without image data, number of images).
func TextSize(value any) (int64, int64) {
	var images int64
	s := stripImages(value, &images)
	return int64(textutil.Len(dumpsU(s))), images
}

// EstimateTokens is estimate_tokens(); ok false is Python's None.
func EstimateTokens(t0 int64, before, after []any) (est int64, ok bool, bi, ai int64) {
	b, bi := TextSize(before)
	a, ai := TextSize(after)
	if t0 == 0 || b == 0 {
		return 0, false, bi, ai
	}
	text := t0 - bi*ImageTokensEst
	if text < 0 {
		text = 0
	}
	q, _ := new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(text), big.NewInt(a)), big.NewInt(b)).Float64()
	return int64(math.RoundToEven(q + float64(ai*ImageTokensEst))), true, bi, ai
}

var imageTypes = []any{"input_image", "image", "image_url"}

func inTypes(v any, set ...any) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

type tok struct{ kind, val string }

func editTokens(value any, out *[]tok) {
	switch x := value.(type) {
	case string:
		*out = append(*out, tok{"t", x})
	case []any:
		for _, v := range x {
			editTokens(v, out)
		}
	case *jsonx.Object:
		t, _ := x.Get("type")
		text, hasText := x.Get("text")
		_, hasContent := x.Get("content")
		_, textIsStr := text.(string)
		switch {
		case inTypes(t, imageTypes...):
			*out = append(*out, tok{"i", ImagePayload(x)})
		case (t == nil || inTypes(t, "text", "input_text", "output_text")) && hasText && textIsStr && !hasContent:
			*out = append(*out, tok{"t", text.(string)})
		default:
			own := jsonx.NewObject()
			x.Each(func(k string, v any) bool {
				if k != "content" {
					own.Set(k, v)
				}
				return true
			})
			kind := "o"
			if get(own, "role") == "user" {
				if ot, has := own.Get("type"); !has || ot == nil || ot == "message" {
					kind = "u"
				}
			}
			*out = append(*out, tok{kind, jsonx.MustMarshal(own, jsonx.NoASCIISorted)})
			c, _ := x.Get("content")
			editTokens(c, out)
		}
	case nil:
	default:
		*out = append(*out, tok{"o", dumpsASCII(x)})
	}
}

// VIEW_LABEL_CHARS: text a model may add beside the images it views.
const ViewLabelChars = 400

// ViewedImages is viewed_images(); nil is Python's None.
func ViewedImages(before, after []any) []any {
	var a, b []tok
	editTokens(before, &a)
	editTokens(after, &b)
	had := map[string]bool{}
	for _, t := range a {
		if t.kind == "i" {
			had[t.val] = true
		}
	}
	var added []string
	for _, t := range b {
		if t.kind == "i" && !had[t.val] {
			added = append(added, t.val)
		}
	}
	if len(added) == 0 {
		return nil
	}
	var a2, b2 []tok
	for _, t := range a {
		if t.kind != "i" {
			a2 = append(a2, t)
		}
	}
	for _, t := range b {
		if t.kind != "i" {
			b2 = append(b2, t)
		}
	}
	i, label := 0, 0
	for _, t := range b2 {
		if i < len(a2) && t == a2[i] {
			i++
		} else if t.kind == "t" {
			label += textutil.Len(t.val)
		} else if t.kind != "u" {
			return nil
		}
	}
	if i < len(a2) || label > ViewLabelChars {
		return nil
	}
	out := make([]any, len(added))
	for k, d := range added {
		out[k] = ImageSize(d)
	}
	return out
}

// StripImageParts is strip_image_parts(): input_image parts replaced by a text stand-in, in place.
func StripImageParts(items []any) int {
	removed := 0
	for _, x := range items {
		it, ok := x.(*jsonx.Object)
		if !ok {
			continue
		}
		content, ok := get(it, "content").([]any)
		if !ok {
			continue
		}
		kept := make([]any, 0, len(content))
		for _, p := range content {
			if po, ok := p.(*jsonx.Object); ok && get(po, "type") == "input_image" {
				removed++
				kept = append(kept, obj("type", "input_text", "text", "[harness] an attached image was removed because the API "+
					"rejected it as invalid image data]"))
			} else {
				kept = append(kept, p)
			}
		}
		it.Set("content", kept)
	}
	return removed
}

// StripReasoningItems is strip_reasoning_items(): reasoning items removed.
func StripReasoningItems(items []any) ([]any, int) {
	kept := make([]any, 0, len(items))
	for _, it := range items {
		if o, ok := it.(*jsonx.Object); ok && get(o, "type") == "reasoning" {
			continue
		}
		kept = append(kept, it)
	}
	return kept, len(items) - len(kept)
}

func devMessage(text string) *jsonx.Object {
	return obj("type", "message", "role", "developer", "content", []any{obj("type", "input_text", "text", text)})
}

func userMessage(parts []any) *jsonx.Object {
	return obj("type", "message", "role", "user", "content", parts)
}

func trimPy(s string) string { return pyx.Strip(s) }

// isPyDigit is str.isdigit() for one character (Unicode Nd plus the superscript/circled digit forms).
func isPyDigit(r rune) bool {
	if r >= '0' && r <= '9' {
		return true
	}
	return unicode.IsDigit(r) || r == '²' || r == '³' || r == '¹' || (r >= 0x2460 && r <= 0x2468) ||
		(r >= 0x2474 && r <= 0x247c) || (r >= 0x2488 && r <= 0x2490) || (r >= 0x24ea && r <= 0x24ea) ||
		(r >= 0x2776 && r <= 0x277e) || (r >= 0x2780 && r <= 0x2788) || (r >= 0x278a && r <= 0x2792)
}

func utf8Valid(b []byte) bool { return utf8.Valid(b) }

func regexpMust(s string) *regexp.Regexp { return regexp.MustCompile(s) }

func urlParse(s string) (*url.URL, error) { return url.Parse(s) }

// pyErrText is str(exc) for the exceptions a tool can raise.
func pyErrText(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		var en syscall.Errno
		if errors.As(pe.Err, &en) {
			t := en.Error()
			if t != "" {
				t = strings.ToUpper(t[:1]) + t[1:]
			}
			return fmt.Sprintf("[Errno %d] %s: %s", int(en), t, pyx.Repr(pe.Path))
		}
	}
	if e, ok := err.(*pyx.Error); ok {
		return e.Msg
	}
	return err.Error()
}
