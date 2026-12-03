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
	}
	for _, s := range plain {
		if Detect(s) {
			t.Errorf("taken for a secret: %q", s)
		}
	}
}

func TestMask(t *testing.T) {
	for in, want := range map[string]string{
		"ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a": "ghp_…4a",
		"Tr0ub4dor&3":      "••••••", // 11 characters: 4 + 2 would show more than half
		"Tr0ub4dor&3x":     "Tr0u…3x",
		"12345678":         "••••••",
		"":                 "••••••",
		"  P@ssw0rd!23$\n": "P@ss…3$",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nabc\n-----END OPENSSH PRIVATE KEY-----": "----…--",
		"ab\ncdefghijklmn": "ab c…mn",
		"пароль-Секрет9!":  "паро…9!",
	} {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}
