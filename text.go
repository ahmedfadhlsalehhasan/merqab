package main

import (
	"html"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const cp1256 = "€پ‚ƒ„…†‡ˆ‰ٹ‹Œچژڈگ‘’“”•–—ک™ڑ›œ‌‍ں ،¢£¤¥¦§¨©ھ«¬­®¯°±²³´µ¶·¸¹؛»¼½¾؟ہءآأؤإئابةتثجحخدذرزسشصض×طظعغـفقكàلâمنهوçèéêëىيîïًٌٍَôُِ÷ّùْûü‎‏ے"

var cp1256Table = []rune(cp1256)

// decodeBytes يحوّل النص إلى UTF-8 حسب الترميز المعلن.
func decodeBytes(b []byte, charset string) string {
	cs := strings.ToLower(strings.TrimSpace(charset))
	switch cs {
	case "windows-1256", "cp1256", "x-cp1256":
		var sb strings.Builder
		for _, c := range b {
			if c < 0x80 {
				sb.WriteByte(c)
			} else {
				sb.WriteRune(cp1256Table[c-0x80])
			}
		}
		return sb.String()
	case "iso-8859-1", "latin1", "windows-1252":
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		return string(r)
	}
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "�")
}

var (
	reTashkeel = regexp.MustCompile(`[\x{0610}-\x{061A}\x{064B}-\x{065F}\x{0670}\x{06D6}-\x{06ED}\x{0640}]`)
	reSpaces   = regexp.MustCompile(`\s+`)
	reScript   = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	reBr       = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</div>|</li>`)
	reTag      = regexp.MustCompile(`<[^>]+>`)
	reHSpace   = regexp.MustCompile(`[ \t\r\f\v\x{00a0}]+`)
	reNL       = regexp.MustCompile(`\n\s*\n+`)
	reSplit    = regexp.MustCompile(`[\n,،;؛]+`)
)

var arReplacer = strings.NewReplacer("إ", "ا", "أ", "ا", "آ", "ا", "ٱ", "ا", "ى", "ي", "ة", "ه", "ؤ", "و", "ئ", "ي", "#", " ", "_", " ")

func norm(s string) string {
	s = strings.ToLower(s)
	s = reTashkeel.ReplaceAllString(s, "")
	s = arReplacer.Replace(s)
	return reSpaces.ReplaceAllString(s, " ")
}

func stripHTML(s string) string {
	s = reScript.ReplaceAllString(s, " ")
	s = reBr.ReplaceAllString(s, "\n")
	s = reTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = reHSpace.ReplaceAllString(s, " ")
	s = reNL.ReplaceAllString(s, "\n")
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func splitWords(s string) []string {
	var out []string
	for _, p := range reSplit.Split(s, -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[:i]
	}
	return cut(s, 220)
}

var dateLayouts = []string{
	time.RFC3339, time.RFC3339Nano, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05",
	"2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02", time.RFC1123Z, time.RFC1123,
	"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "2 Jan 2006 15:04:05 -0700",
}

// parseDate يعيد الوقت بالثواني (0 إذا تعذر).
func parseDate(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if t, err := mail.ParseDate(s); err == nil {
		return float64(t.Unix())
	}
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return float64(t.Unix())
		}
	}
	return 0
}

// matchItem يعيد الكلمات المطابقة وأرقام ملفات الرصد.
func matchItem(title, summary string, profiles []*Profile) ([]string, []int64) {
	t := norm(title + " \n " + summary)
	var matched []string
	var pids []int64
	seen := map[string]bool{}
	for _, p := range profiles {
		inc := splitWords(p.IncludeWords)
		if len(inc) == 0 || p.Active == 0 {
			continue
		}
		excluded := false
		for _, w := range splitWords(p.ExcludeWords) {
			if strings.Contains(t, norm(w)) {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		var hits []string
		switch p.Mode {
		case "all":
			all := true
			for _, w := range inc {
				if !strings.Contains(t, norm(w)) {
					all = false
					break
				}
			}
			if all {
				hits = inc
			}
		case "phrase":
			for _, w := range inc {
				re, err := regexp.Compile(`(^|[^\p{L}\p{N}])` + regexp.QuoteMeta(norm(w)) + `($|[^\p{L}\p{N}])`)
				if err == nil && re.MatchString(t) {
					hits = append(hits, w)
				}
			}
		default:
			for _, w := range inc {
				if strings.Contains(t, norm(w)) {
					hits = append(hits, w)
				}
			}
		}
		if len(hits) > 0 {
			pids = append(pids, p.ID)
			for _, h := range hits {
				if !seen[h] {
					seen[h] = true
					matched = append(matched, h)
				}
			}
		}
	}
	return matched, pids
}
