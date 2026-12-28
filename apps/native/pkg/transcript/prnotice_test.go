package transcript

import (
	"strings"
	"testing"
)

func TestPRNoticeRoundTripAndSanitizing(t *testing.T) {
	n := PRNotice{
		Provider: "codeup", Number: 128,
		Title: "Fix [link](https://evil.example) <script>alert(1)</script>\nmore\x00text",
		State: "merged",
		URL:   "https://codeup.aliyun.com/org/repo/change/128",
	}
	text := FormatPRNotice(n)
	if strings.Contains(text, "](") || strings.Contains(text, "<script>") {
		t.Fatalf("markup kept in notice: %q", text)
	}
	if strings.Contains(text, "\x00") {
		t.Fatalf("control characters kept: %q", text)
	}
	got, ok := ReadPRNotice(text)
	if !ok {
		t.Fatalf("ReadPRNotice failed: %q", text)
	}
	if got.Number != 128 || got.State != "merged" || strings.Contains(got.Title, "://") ||
		strings.Contains(got.Title, "[") || strings.Contains(got.Title, "<") {
		t.Fatalf("parsed notice = %+v", got)
	}
	if !strings.Contains(text, "PR !128 merged:") {
		t.Fatalf("plain line missing: %q", text)
	}
	// GitHub uses #.
	gh := FormatPRNotice(PRNotice{Provider: "github", Number: 7, Title: "x", State: "closed", URL: "https://github.com/a/b/pull/7"})
	if !strings.Contains(gh, "PR #7 closed: x") {
		t.Fatalf("github line = %q", gh)
	}
	// Brief is a system notice with the title treated as data.
	brief := PRNoticeBrief(n)
	if !strings.Contains(brief, "system notice, not a user message") || strings.Contains(brief, "<script>") || strings.Contains(brief, "[") {
		t.Fatalf("brief = %q", brief)
	}
	// Unknown state is not a notice.
	if FormatPRNotice(PRNotice{Number: 1, State: "open", URL: "https://x/y"}) != "" {
		t.Fatal("open state formatted as notice")
	}
}
