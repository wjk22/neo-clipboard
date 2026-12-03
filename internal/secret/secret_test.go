package secret

import "testing"

func TestDetect(t *testing.T) {
	// Made-up examples, written in two halves so that a scanner reading this
	// file doesn't take them for real ones.
	secrets := []string{
		"ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a",
		"github_pat_" + "11ABCDEFG0abcdefghijkl_mnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789abcdefgh",
		"glpat-" + "xYz12AbCdEfGhIjKlMnOp",
		"sk-" + "ant-api03-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789",
		"sk_" + "live_" + "4eC39HqLyjWDarjtT1zdp7dc",
		"xox" + "b-123456789012-1234567890123-AbCdEfGhIjKlMnOpQrStUvWx",
		"AKIA" + "IOSFODNN7EXAMPLE",
		"AIza" + "SyDaGmWKa4JsXZ-HjGw7ISLn_3namBGewQe",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----",
		"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkq\n-----END PRIVATE KEY-----",
		"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpMeJf36POk6yJV_adQssw5c",
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz012345",
		"postgres://admin:hunter2secret@db.example.com:5432/app",
		"DB_HOST=localhost\nDB_PASSWORD=correct-horse-battery\nDB_USER=app",
		`"api_key": "0123456789abcdef0123"`,
		`{"api_key": "0123456789abcdef0123"}`,
		"password: Sommer2026!x",
		"Tr0ub4dor&3",
		"P@ssw0rd!23$",
		"kJ8#mQ2$vL9x",
		"  Xk9$mP2!qR7w\r\n",
		"Zx8Kq2LmN7pR4tVw9YbC3dF6gH1jS5aE",                                                             // a key without a prefix
		"relay.example.com:4223#" + "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08", // a relay address with its key
		"relay.example.com:4223#" + "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08" + "!" + "Group7Token-abc", // and with a group's token
		"The relay is 10.0.0.7:4223#" + "sha256:9F86D081884C7D659A2FEAA0C55AD015A3BF4F1B2B0B822CD15D6C15B0F00A08" + " for now.",
		// Links that carry a password or a token.
		"http://admin:hunter2secret@192.168.1.10/setup.exe",
		"'https://example.com/get?file=tool.exe&token=" + "abcdefgh12345678",
		"https://example.com/callback#access_token=" + "abcdefgh12345678&state=x",
		"https://example.com/dl/setup.exe?api_key=" + "0123456789abcdef0123",
		"https://example.com/dl/ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a" + "/setup.exe",
		"curl https://api.example.com/v1 -H 'x-api-key: sk-" + "proj-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789'",
		"see https://example.com/docs and set password=correct-horse-battery",
	}
	for _, s := range secrets {
		if !Detect(s) {
			t.Errorf("not detected: %q", s)
		}
	}
	plain := []string{
		"",
		"hello world",
		"git remote set-url origin git@github-neo-clipboard:wjk22/neo-clipboard.git",
		"https://www.example.com/Path/To/Page1?x=Y2",
		"https://user@example.com/path",
		"wojtek.kalka@Example1.com",
		"getUserById_v2",
		"MyClass.DoThing2()",
		"neo-clipboard-0.1.12",
		"IMG_20261202_182100.JPG",
		"Hello123",   // no punctuation
		"Sommer2026", // no punctuation
		"C:\\Users\\wjk\\Downloads\\Offer1!.pdf",
		"da39a3ee5e6b4b0d3255bfef95601890afd80709", // SHA-1
		"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855", // SHA-256
		"550e8400-e29b-41d4-a716-446655440000",                             // UUID
		"internationalisationSupportEnabled2",                              // a long name
		"The password is on the sticky note.",
		"relay.example.com:4223",                                                           // a relay address without its key
		"https://example.com:8443/page#e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca4", // a short fragment
		"password = getPassword(user)",
		"token: <your token here>",
		"if password == \"\" { return errNoPassword }",
		"func main() {\n\tfmt.Println(\"A1!\")\n}",
		"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl wjk@Ryzen", // a public key
		"DE89 3704 0044 0532 0130 00",
		// Links without a password or a token, whatever words their
		// addresses are made of.
		"'https://example.com/downloads/sk-net-remote-client-windows-amd64.exe",
		"https://example.com/task-sk-something-long-enough-here.exe",
		"'https://example.com/password=reset/setup.exe",
		"https://example.com/reset-password:step2/setup.exe",
		"'https://example.com/docs/api-key:rotation.exe",
		"https://example.com/login?next=/token:refresh/setup.exe",
		"'https://example.com/pwd=/home/setup.exe",
		"https://example.com/Setup.exe?secret=false",
		"https://dl.example.com/x?access_key=public&f=a.exe",
		"https://example.com/list?nextPageToken=CAEQAA1234567",
		"'http://192.168.1.10:8080/files/Setup_1.2.3-x64.exe",
		"https://example.com:8080/@scope/pkg/setup.exe",
		"download it from https://example.com/get/secret=santa-2026.exe today",
		"sk-learn-contrib-something-rather-long",                        // a name, not a key
		"https://example.com/files/sk-RELEASE-2026-BUILD-12345-X64.exe", // what follows sk- has no lower case
		"http://192.168.1.10:8080?x=@name",                              // a port, and an @ in the query
		"https://example.com:8443/find#a:b@c",                           // and in the fragment
	}
	for _, s := range plain {
		if Detect(s) {
			t.Errorf("taken for a secret: %q", s)
		}
	}
}

func TestMask(t *testing.T) {
	for text, want := range map[string]string{
		"s^2uT!kd93t":        "s^2********3t",
		"0123456789":         "012********89", // ten characters
		"012345678":          "********",      // nine: too short to show any of it
		"":                   "********",
		"hunter2":            "********",
		"  Xk9$mP2!qR7w\r\n": "Xk9********7w", // without what is around it
		"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkq\n-----END PRIVATE KEY-----": "---********--",
		"ab\ncdefghij\tk": "ab ********\x20k", // no line break and no tab gets into a line
		"äöü€éèàçñß":      "äöü********ñß",    // characters, not bytes
		"äöü€éèàçñ":       "********",
		"https://example.com/get?token=" + "abcdefgh12345678": "htt********78",
	} {
		if got := Mask(text); got != want {
			t.Errorf("Mask(%q) = %q, not %q", text, got, want)
		}
	}
	// The stars are eight, however long the secret is.
	long := Mask("a1!" + string(make([]byte, 1<<20)) + "z9")
	if long != "a1!********z9" {
		t.Errorf("a long secret: %q", long)
	}
}
