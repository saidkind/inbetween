package media

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestSubtitleTiming(t *testing.T) {
	const srt = "\ufeff1\r\n00:00:01,500 --> 00:00:03,250\r\n上面一行\r\n下面一行\r\n"
	got, err := normalizeSubtitles([]byte(srt), false)
	if err != nil || got != "WEBVTT\n\n00:00:01.500 --> 00:00:03.250\n上面一行\n下面一行\n\n" {
		t.Fatalf("conversion = %q, %v", got, err)
	}
	const vtt = "WEBVTT\n\nNOTE comment\n\nspeaker\n01:02.000 --> 01:04.000 align:start\nspeech\n"
	got, err = normalizeSubtitles([]byte(vtt), true)
	if err != nil || !strings.Contains(got, "speaker\n00:01:02.000 --> 00:01:04.000 align:start\nspeech") {
		t.Fatalf("cue settings = %q, %v", got, err)
	}
	if _, err := normalizeSubtitles([]byte("00:00:02,000 --> 00:00:01,000\ntext"), false); err == nil {
		t.Fatal("accepted reversed timestamps")
	}
}

func TestLegacyStyledSubtitle(t *testing.T) {
	script := "[V4 Styles]\nFormat: Name, Alignment\nStyle: Default,6\n[Events]\n" +
		"Format: Marked,Start,End,Style,Name,MarginL,MarginR,MarginV,Effect,Text\n" +
		"Dialogue: Marked=1,0:00:01.20,0:00:04.00,Default,,0,0,0,,{\\b1}你好,world\\N两行"
	units := utf16.Encode([]rune(script))
	buf := []byte{0xff, 0xfe}
	for _, u := range units {
		buf = binary.LittleEndian.AppendUint16(buf, u)
	}
	dir := t.TempDir()
	if err := SaveSubtitle(context.Background(), dir, "台词.SSA", strings.NewReader(string(buf))); err != nil {
		t.Fatal(err)
	}
	ass, err := os.ReadFile(filepath.Join(dir, "subtitles.ass"))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Style: Default,8", "Format: Layer,Start", "Dialogue: 0,0:00:01.20", "{\\b1}你好,world\\N两行"} {
		if !strings.Contains(string(ass), part) {
			t.Errorf("missing %q in %s", part, ass)
		}
	}
	if _, err := prepareScript(strings.Replace(script, "0:00:04.00", "0:00:00.20", 1)); err == nil {
		t.Fatal("accepted reversed dialogue timestamps")
	}
}
