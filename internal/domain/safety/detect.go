package safety

import (
	"strings"
	"time"
)

// The built-in detectors.
const (
	DetectEmail    = "email"
	DetectPhone    = "phone"
	DetectChinaID  = "china_id"
	DetectBankCard = "bank_card"
	DetectAPIKey   = "api_key"
)

// Detectors lists the built-in detectors.
var Detectors = []string{DetectEmail, DetectPhone, DetectChinaID, DetectBankCard, DetectAPIKey}

// Span is a match in a text, as byte offsets.
type Span struct{ Start, End int }

// Detect appends the matches of a detector in text to dst, in order and
// without overlaps.
func Detect(dst []Span, detector, text string) []Span {
	switch detector {
	case DetectEmail:
		return emails(dst, text)
	case DetectPhone:
		return numbers(dst, text, phoneAt)
	case DetectChinaID:
		return numbers(dst, text, chinaIDAt)
	case DetectBankCard:
		return numbers(dst, text, bankCardAt)
	case DetectAPIKey:
		return apiKeys(dst, text)
	}
	return dst
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
func isAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
func isAlnum(c byte) bool { return isDigit(c) || isAlpha(c) }

// isToken reports a character an address, a key or a token may hold.
func isToken(c byte) bool {
	return isAlnum(c) || strings.IndexByte("._%+-@/=~", c) >= 0
}

// RunStart returns where the run of such characters around offset i of
// text begins.
func RunStart(text string, i int) int {
	for i > 0 && isToken(text[i-1]) {
		i--
	}
	return i
}

// isNumeric reports a character a written number may hold.
func isNumeric(c byte) bool { return isDigit(c) || strings.IndexByte(" -.()+", c) >= 0 }

// maxNumeric is longer than any number a detector finds, with separators.
const maxNumeric = 48

// Open returns where in text the last match could begin that more text
// may complete, extend or undo: what follows it is not decided yet. It is
// len(text) when nothing is open.
func Open(detector, text string) int {
	n := len(text)
	switch detector {
	case DetectPhone, DetectChinaID, DetectBankCard:
		i := n
		for i > 0 && n-i < maxNumeric && isNumeric(text[i-1]) {
			i--
		}
		for i < n && !isDigit(text[i]) && text[i] != '+' && text[i] != '(' {
			i++
		}
		return i
	case DetectAPIKey, DetectEmail:
		i := RunStart(text, n)
		if detector == DetectAPIKey {
			if b := openPEM(text); b < i {
				return b
			}
		}
		return i
	}
	return n
}

// emails finds addresses: a local part of up to 64 characters, and a
// domain of two or more labels whose last has two or more letters.
func emails(dst []Span, text string) []Span {
	for from := 0; ; {
		at := strings.IndexByte(text[from:], '@')
		if at < 0 {
			return dst
		}
		at += from
		start := at
		for start > from && at-start < 64 && (isAlnum(text[start-1]) || strings.IndexByte("._%+-", text[start-1]) >= 0) {
			start--
		}
		for start < at && !isAlnum(text[start]) && text[start] != '_' {
			start++
		}
		end := at + 1
		for end < len(text) && end-at <= 254 && (isAlnum(text[end]) || text[end] == '.' || text[end] == '-') {
			end++
		}
		host := strings.TrimRight(text[at+1:end], ".-")
		from = at + 1
		dot := strings.LastIndexByte(host, '.')
		if start == at || dot <= 0 || host[0] == '.' || strings.Contains(host, "..") {
			continue
		}
		top, letters := host[dot+1:], 0
		for i := range len(top) {
			if isAlpha(top[i]) {
				letters++
			}
		}
		if letters < 2 || (letters != len(top) && !strings.HasPrefix(strings.ToLower(top), "xn--")) {
			continue
		}
		from = at + 1 + len(host)
		dst = append(dst, Span{start, from})
	}
}

// numbers tries match at each place a number may begin: not after a
// letter, a digit or a digit's decimal point. match returns the end, zero
// for none.
func numbers(dst []Span, text string, match func(string, int) int) []Span {
	for i := 0; i < len(text); {
		c := text[i]
		if !isDigit(c) && c != '+' && c != '(' {
			i++
			continue
		}
		if i > 0 && (isAlnum(text[i-1]) || (i > 1 && text[i-1] == '.' && isDigit(text[i-2]))) {
			i++
			continue
		}
		if end := match(text, i); end > 0 {
			dst = append(dst, Span{i, end})
			i = end
			continue
		}
		i++
	}
	return dst
}

// digitsAt reads groups of digits from i, of the given lengths, each but
// the first after one separator of seps, and returns the end, zero when
// they are not there or a digit follows.
func digitsAt(text string, i int, seps string, groups ...int) int {
	for g, n := range groups {
		if g > 0 {
			if i >= len(text) || strings.IndexByte(seps, text[i]) < 0 {
				return 0
			}
			i++
		}
		for range n {
			if i >= len(text) || !isDigit(text[i]) {
				return 0
			}
			i++
		}
	}
	if i < len(text) && isDigit(text[i]) {
		return 0
	}
	return i
}

// phoneAt matches a Chinese mobile number, with or without +86 or 0086, a
// Chinese landline with its area code, a North American number with
// separators, and any number in international form, with a plus sign.
func phoneAt(text string, i int) int {
	mobile := func(i int) int {
		if i+1 >= len(text) || text[i] != '1' || text[i+1] < '3' {
			return 0
		}
		for _, groups := range [][]int{{11}, {3, 4, 4}} {
			if end := digitsAt(text, i, " -", groups...); end > 0 && (end == len(text) || !isAlnum(text[end])) {
				return end
			}
		}
		return 0
	}
	rest := text[i:]
	for _, prefix := range []string{"+86", "0086", "86"} {
		if after, ok := strings.CutPrefix(rest, prefix); ok {
			j := i + len(prefix)
			if after != "" && (after[0] == ' ' || after[0] == '-') {
				j++
			}
			if end := mobile(j); end > 0 {
				return end
			}
		}
	}
	if end := mobile(i); end > 0 {
		return end
	}
	switch {
	case rest[0] == '+':
		return internationalAt(text, i)
	case rest[0] == '(':
		// (555) 123-4567
		if end := digitsAt(text, i+1, "", 3); end > 0 && end+1 < len(text) && text[end] == ')' && text[i+1] >= '2' {
			end++
			if text[end] == ' ' || text[end] == '-' {
				end++
			}
			return digitsAt(text, end, " .-", 3, 4)
		}
		return 0
	case rest[0] == '0':
		for _, groups := range [][]int{{3, 8}, {4, 8}, {4, 7}} {
			if len(rest) > 1 && rest[1] != '0' {
				if end := digitsAt(text, i, "- ", groups...); end > 0 {
					return end
				}
			}
		}
		return 0
	case rest[0] >= '2':
		if end := digitsAt(text, i, "-. ", 3, 3, 4); end > 0 && rest[4] >= '2' {
			return end
		}
	}
	return 0
}

// internationalAt matches a plus sign and 8 to 15 digits, in groups with
// single separators or an area code in parentheses.
func internationalAt(text string, i int) int {
	digits, end, sep := 0, 0, true
	for j := i + 1; j < len(text) && j-i < maxNumeric; j++ {
		c := text[j]
		switch {
		case isDigit(c):
			digits++
			end, sep = j+1, false
			continue
		case c == '(' || c == ')':
			continue
		case strings.IndexByte(" -.", c) >= 0 && !sep:
			sep = true
			continue
		}
		break
	}
	if digits < 8 || digits > 15 || text[i+1] == '0' || !isDigit(text[i+1]) {
		return 0
	}
	return end
}

var idWeights = [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}

// chinaIDAt matches a resident identity number of 18 characters whose
// region, birth date and check character are right.
func chinaIDAt(text string, i int) int {
	if i+18 > len(text) || (i+18 < len(text) && isAlnum(text[i+18])) {
		return 0
	}
	id, sum := text[i:i+18], 0
	for j, w := range idWeights {
		if !isDigit(id[j]) {
			return 0
		}
		sum += int(id[j]-'0') * w
	}
	last := id[17]
	if last == 'x' {
		last = 'X'
	}
	if "10X98765432"[sum%11] != last || id[0] < '1' || id[0] > '8' {
		return 0
	}
	if _, err := time.Parse("20060102", id[6:14]); err != nil || id[6:8] < "18" || id[6:8] > "20" {
		return 0
	}
	return i + 18
}

// bankCardAt matches a card number of 14 to 19 digits, together or in the
// groups cards print, with a right Luhn check digit. Numbers that begin
// with 0, 1, 7 or 8 are no payment cards.
func bankCardAt(text string, i int) int {
	if strings.IndexByte("234569", text[i]) < 0 {
		return 0
	}
	for _, groups := range [][]int{{19}, {18}, {17}, {16}, {15}, {14}, {4, 4, 4, 4, 3}, {4, 4, 4, 4, 2}, {4, 4, 4, 4, 1},
		{4, 4, 4, 4}, {6, 13}, {6, 12}, {6, 10}, {4, 6, 5}, {4, 6, 4}} {
		end := digitsAt(text, i, " -", groups...)
		if end == 0 || (end < len(text) && isAlnum(text[end])) {
			continue
		}
		if luhn(text[i:end]) {
			return end
		}
	}
	return 0
}

func luhn(s string) bool {
	sum, double, same := 0, false, true
	for i := len(s) - 1; i >= 0; i-- {
		if !isDigit(s[i]) {
			continue
		}
		d := int(s[i] - '0')
		same = same && s[i] == s[0]
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0 && !same
}

// keyForm is a secret that announces itself with a prefix.
type keyForm struct {
	prefix string
	// min is the least number of characters after the prefix.
	min int
	// extra are the characters a key may hold beside letters and digits.
	extra string
}

var keyForms = [...]keyForm{
	{"sk-", 20, "-_"},     // OpenAI, Anthropic, DeepSeek, Moonshot, DashScope
	{"sk_live_", 16, ""},  // Stripe
	{"sk_test_", 16, ""},  // Stripe
	{"rk_live_", 16, ""},  // Stripe
	{"whsec_", 24, "+/="}, // webhook secrets
	{"weir_", 20, "_-"},   // weir's own keys
	{"AKIA", 16, ""},      // AWS
	{"ASIA", 16, ""},      // AWS, temporary
	{"LTAI", 12, ""},      // Alibaba Cloud
	{"AKID", 28, ""},      // Tencent Cloud
	{"AIza", 35, "-_"},    // Google
	{"ghp_", 30, ""},      // GitHub
	{"gho_", 30, ""},
	{"ghu_", 30, ""},
	{"ghs_", 30, ""},
	{"ghr_", 30, ""},
	{"github_pat_", 30, "_"},
	{"glpat-", 20, "-_."}, // GitLab
	{"xoxb-", 20, "-"},    // Slack
	{"xoxp-", 20, "-"},
	{"xoxa-", 20, "-"},
	{"xoxs-", 20, "-"},
	{"hf_", 30, ""},     // Hugging Face
	{"npm_", 30, ""},    // npm
	{"xai-", 40, "-_"},  // xAI
	{"gsk_", 40, ""},    // Groq
	{"eyJ", 30, "-_.="}, // JSON Web Tokens
}

const (
	pemBegin = "-----BEGIN "
	pemKey   = "PRIVATE KEY"
	pemDash  = "-----"
)

// apiKeys finds secrets in the well-known forms, JSON Web Tokens and PEM
// private keys. A private key without its end reaches to the end of the
// text.
func apiKeys(dst []Span, text string) []Span {
	var none failedRuns
	for i := 0; i < len(text); {
		if i > 0 && (isAlnum(text[i-1]) || text[i-1] == '_') {
			i++
			continue
		}
		if end := keyAt(text, i, &none); end > 0 {
			dst = append(dst, Span{i, end})
			i = end
			continue
		}
		i++
	}
	return dst
}

// failedRuns holds, for each form, where the last run of characters ends
// that was too little for a key. What begins later in the same run is
// less still, so it is not read again: a text of many beginnings would
// take quadratic time otherwise.
type failedRuns [len(keyForms)]int

func keyAt(text string, i int, none *failedRuns) int {
	rest := text[i:]
	switch rest[0] {
	case '-':
		if !strings.HasPrefix(rest, pemBegin) {
			return 0
		}
		header := strings.Index(rest[len(pemBegin):], pemDash)
		if header < 0 || header > 40 || !strings.HasSuffix(rest[len(pemBegin):len(pemBegin)+header], pemKey) {
			return 0
		}
		if end := strings.Index(rest, "-----END "); end > 0 {
			if tail := strings.Index(rest[end+9:], pemDash); tail >= 0 {
				return i + end + 9 + tail + len(pemDash)
			}
		}
		return len(text)
	case 's', 'r', 'w', 'A', 'L', 'g', 'x', 'h', 'n', 'e':
	default:
		return 0
	}
	for form, f := range keyForms {
		after, ok := strings.CutPrefix(rest, f.prefix)
		if !ok || i+len(f.prefix) < none[form] {
			continue
		}
		n, digits := 0, 0
		for n < len(after) && (isAlnum(after[n]) || strings.IndexByte(f.extra, after[n]) >= 0) {
			if isDigit(after[n]) {
				digits++
			}
			n++
		}
		// Without a digit it is a word, such as "sk-learn-compatible-estimators",
		// and a token has three parts or more, and perhaps a full stop after it.
		if n < f.min || digits == 0 || (f.prefix == "eyJ" && strings.Count(after[:n], ".") < 2) {
			none[form] = i + len(f.prefix) + n
			continue
		}
		return i + len(f.prefix) + len(strings.TrimRight(after[:n], ".-"))
	}
	return 0
}

// openPEM returns where a private key begins whose end is not there yet,
// or whose header is not whole.
func openPEM(text string) int {
	i := strings.LastIndex(text, pemBegin)
	if i < 0 {
		return len(text)
	}
	rest := text[i+len(pemBegin):]
	header := strings.Index(rest, pemDash)
	switch {
	case header < 0 && len(rest) <= 40:
		return i
	case header < 0 || header > 40 || !strings.HasSuffix(rest[:header], pemKey):
		return len(text)
	}
	if _, after, ok := strings.Cut(rest, "-----END "); ok && strings.Contains(after, pemDash) {
		return len(text)
	}
	return i
}
