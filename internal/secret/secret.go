// Package secret spots copied text that looks like a key, token or password,
// and says how a secret is shown while it is hidden.
//
// Detection is a best effort: it knows common token formats and what a
// password usually looks like. It will miss some secrets and take a few
// harmless strings for one; a person can tag or reveal an entry by hand.
package secret

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Formats that mark a secret wherever they appear in a text.
var anywhere = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----`),
	regexp.MustCompile(`\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{30,}`),                        // GitHub
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}`),                                  // GitHub
	regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`),                                      // GitLab
	regexp.MustCompile(`\b[sr]k_(live|test)_[A-Za-z0-9]{16,}`),                            // Stripe
	regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9-]{10,}`),                                  // Slack
	regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`),                                     // AWS access key ID
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`),                                         // Google API key
	regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}`),                                           // npm
	regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}`),                                           // Hugging Face
	regexp.MustCompile(`\bAGE-SECRET-KEY-1[A-Z0-9]{50,}`),                                 // age
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`), // JWT
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/-]{20,}`),
	// A link with a name and a password before its host. They end where the
	// path, the query or the fragment begins: a port and an @ further on,
	// as in http://host:8080?x=@name, are none.
	regexp.MustCompile(`\b[a-zA-Z][a-zA-Z0-9+.-]*://[^\s/:@?#]+:[^\s/@?#]+@`),
	// A Neo Remote relay address with its key, host:port#key, and with a
	// group's token behind it, host:port#key!token.
	regexp.MustCompile(`(?i)\b[a-z0-9.-]+:[0-9]{1,5}#(sha256:)?[0-9a-f]{64}([^0-9a-z]|$)`),
}

// What names a secret where it is given a value: password = value,
// api_key: value, ?token=value.
const named = `(password|passwd|passwort|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|client[_-]?secret)`

var (
	// A key of OpenAI or Anthropic, if what follows sk- is mixed as a key
	// is; see mixed.
	sk = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}`)
	// password = value, api_key: value and the like, with a value that is not
	// code; also as the last or only member of a JSON object. It is looked
	// for outside of links.
	assigned = regexp.MustCompile(`(?i)` + named + `["']?\s*[=:]\s*["']?[A-Za-z0-9+/_.!@#%^&*~=-]{8,}["']?\s*($|[\r\n,;}])`)
	// A link, as far as it goes in a text.
	link = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)
	// In a link, a parameter of such a name with a value: ?token=…,
	// &access_token=…, #api_key=…
	parameter = regexp.MustCompile(`(?i)[?&#;]([a-z0-9]+[_.-])*` + named + `=[^&#;]{8,}`)
)

// mixed reports whether a word has lower case, upper case and a digit, as a
// key made of random characters has. A name with hyphens that happens to
// start with sk-, as in the address of a download, has not.
func mixed(word string) bool {
	var lower, upper, digit bool
	for _, r := range word {
		lower = lower || r >= 'a' && r <= 'z'
		upper = upper || r >= 'A' && r <= 'Z'
		digit = digit || r >= '0' && r <= '9'
	}
	return lower && upper && digit
}

// Detect reports whether a copied text looks like a secret.
//
// A link is one only if it carries a password or a token: a password before
// its host, a token of a known format, or a parameter named like one with a
// value. Its path is not read as "password = value", whatever words it is
// made of.
func Detect(text string) bool {
	for _, re := range anywhere {
		if re.MatchString(text) {
			return true
		}
	}
	if slices.ContainsFunc(sk.FindAllString(text, -1), func(key string) bool { return mixed(key[len("sk-"):]) }) {
		return true
	}
	if slices.ContainsFunc(link.FindAllString(text, -1), parameter.MatchString) {
		return true
	}
	if assigned.MatchString(link.ReplaceAllString(text, " ")) {
		return true
	}
	word := strings.TrimSpace(text)
	if word == "" || strings.ContainsFunc(word, unicode.IsSpace) {
		return false
	}
	return passwordLike(word) || randomLike(word)
}

// passwordLike: one word of 8 to 64 characters with lower case, upper case, a
// digit and punctuation that is not just what names and versions are made of.
func passwordLike(word string) bool {
	n := len([]rune(word))
	if n < 8 || n > 64 || strings.Contains(word, "://") || strings.ContainsAny(word, `/\`) {
		return false
	}
	var lower, upper, digit, symbol bool
	for _, r := range word {
		switch {
		case unicode.IsLower(r):
			lower = true
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsDigit(r):
			digit = true
		case strings.ContainsRune("_-.@:,()[]{}<>='\"", r):
			// identifiers, file names, versions, e-mail addresses, code
		default:
			symbol = true
		}
	}
	return lower && upper && digit && symbol
}

// randomLike: one long word of letters and digits that is too evenly mixed to
// be a name, such as a key without a known prefix. Hex strings (hashes, IDs)
// are not secrets.
func randomLike(word string) bool {
	if len(word) < 24 || len(word) > 512 {
		return false
	}
	var lower, upper, digit bool
	count := map[rune]int{}
	for _, r := range word {
		switch {
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		case strings.ContainsRune("+/=_-", r):
		default:
			return false
		}
		count[r]++
	}
	if !lower || !upper || !digit {
		return false
	}
	bits := 0.0
	for _, c := range count {
		p := float64(c) / float64(len(word))
		bits -= p * math.Log2(p)
	}
	return bits >= 4
}

// Stars stand for what of a secret is not shown: always eight, so that they
// don't tell how long it is.
const Stars = "********"

// Mask is how a secret is shown while it is hidden: its first three
// characters, eight stars and its last two, as s^2********3t. That is
// enough to tell one secret from another. A secret of fewer than ten
// characters would give too much of itself away, and is the stars alone.
// A line break or a tab among the five is shown as a space.
func Mask(text string) string {
	text = strings.TrimSpace(text)
	// Ten characters are at most forty bytes: a long text is not counted
	// to its end.
	if len(text) < 40 && utf8.RuneCountInString(text) < 10 {
		return Stars
	}
	head, tail := 0, len(text)
	for range 3 {
		_, n := utf8.DecodeRuneInString(text[head:])
		head += n
	}
	for range 2 {
		_, n := utf8.DecodeLastRuneInString(text[:tail])
		tail -= n
	}
	plain := func(part string) string {
		return strings.Map(func(c rune) rune {
			if unicode.IsControl(c) {
				return ' '
			}
			return c
		}, strings.ToValidUTF8(part, "?"))
	}
	return plain(text[:head]) + Stars + plain(text[tail:])
}
