package librus

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var (
	tagRe    = regexp.MustCompile(`<[^>]*>`)
	lessonRe = regexp.MustCompile(`(?s)Lekcja:\s*(.*?)\s*Temat zajęć:`)
	detailRe = regexp.MustCompile(`przegladaj_nb/szczegoly/(\d+)`)
)

func addNamesFromHTML(page string, byID map[string]Attendance, add func(string, string)) {
	tokenizer := html.NewTokenizer(strings.NewReader(page))
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return
		case html.StartTagToken:
		default:
			continue
		}
		token := tokenizer.Token()
		if token.Data != "a" {
			continue
		}
		attrs := make(map[string]string, len(token.Attr))
		for _, attr := range token.Attr {
			attrs[attr.Key] = attr.Val
		}
		if !hasClass(attrs["class"], "ocena") {
			continue
		}
		title, hasTitle := attrs["title"]
		onclick, hasOnclick := attrs["onclick"]
		if !hasTitle || !hasOnclick {
			continue
		}
		match := detailRe.FindStringSubmatch(onclick)
		if match == nil {
			continue
		}
		entry, ok := byID[match[1]]
		if !ok {
			continue
		}
		title = strings.ReplaceAll(title, "\u00a0", " ")
		name := lessonRe.FindStringSubmatch(tagRe.ReplaceAllString(title, ""))
		if name == nil {
			continue
		}
		add(string(entry.Lesson.Id), name[1])
	}
}

func hasClass(classes, want string) bool {
	for _, class := range strings.Fields(classes) {
		if class == want {
			return true
		}
	}
	return false
}
