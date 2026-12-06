package popup

import "runtime"

// The help that /? brings up over the list: the keys, and how to search.
// Each line is what is pressed or typed, and what it does. An empty line
// sets a group apart.
var (
	HelpKeys = [][2]string{
		{"Enter", "paste the entry, or the marked entries in the order they were marked in"},
		{"Shift+Enter", "paste the text of it: what is written in a picture, a rich copy without its formatting"},
		{"Ctrl+Enter", "paste the text of it on one line"},
		{"", ""},
		{"↑ ↓", "previous and next entry; PgUp, PgDn, Ctrl+Home, Ctrl+End move further"},
		{"←", "open the details, close the preview"},
		{"→", "open the preview, close the details"},
		{"Shift+D  Shift+P", "details and preview, on and off"},
		{"", ""},
		{"Space  Insert", "mark the entry; right behind a search word, Space is a space"},
		{"Shift+T", "tags of the entry or of all marked ones; #pin keeps it on top, #keep however old it gets"},
		{"Del", "move to the trash; in the trash, delete for good"},
		{"Shift+V", "view a secret, shown as abc********yz otherwise, until the selection moves"},
		{"Shift+R", "in the trash: restore"},
		{"", ""},
		{"Tab", "plain lines or two columns"},
		{"Shift+Tab", "next persona"},
		{"Shift+S", "settings"},
		{"Esc", "back, close"},
	}
	HelpSearch = [][2]string{
		{"invoice mai", "words, all of them: each starts a word of the content, a picture's text, the title or a tag"},
		{"#bank", "a tag: #pin  #keep  #secret  #app:excel  #format:json"},
		{"/p", "a type: /t text  /p pictures  /l links  /f files  /s secrets"},
		{"@wojtek", "who copied it; finds wojtek and every wojtek-… persona"},
		{"@!today", "when: @!yesterday  @!now-2h  @!now-7d  @!2026-12  @!2026-12-02"},
		{"0x3f", "the entry with this number"},
		{`\#bank  \@!today`, "the same, as a shell wants them on the command line"},
		{"#mem-home", "a memory: tag what you paste often, and #keep; #mem-home Enter pastes it"},
		{"", ""},
		{"/trash", "the trash: what Del moved there"},
		{"/?", "this help"},
	}
)

// A Mac's keyboard has no Insert key, and a small one no Del: there it is
// Fn with the key that deletes backwards.
func init() {
	if runtime.GOOS != "darwin" {
		return
	}
	for i, key := range HelpKeys {
		switch key[0] {
		case "Space  Insert":
			HelpKeys[i][0] = "Space"
		case "Del":
			HelpKeys[i][1] += "; on a keyboard without Del, Fn+Delete"
		}
	}
}

// Help is the help's two columns; with nuts installed, with what
// translation adds to them.
func (m *Model) Help() (keys, search [][2]string) {
	if m.Translator == nil {
		return HelpKeys, HelpSearch
	}
	for _, k := range HelpKeys {
		keys = append(keys, k)
		switch k[0] {
		case "Shift+Enter":
			keys[len(keys)-1][1] = k[1] + "; with /nuts on, a text's translation"
		case "Ctrl+Enter":
			keys = append(keys, [2]string{"Ctrl+Tab", "with /nuts on for two languages: translate the entry the other way"})
		}
	}
	for _, s := range HelpSearch {
		if s[0] == "/trash" {
			search = append(search, [2]string{"/nuts en-pl", "translate what you copy both ways, shown in the preview, until /nuts off or the tray icon turns it off"})
			search = append(search, [2]string{"/nuts en", "translate what you copy into one language, whatever it is in"})
		}
		search = append(search, s)
	}
	return keys, search
}
