package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/text/encoding/simplifiedchinese"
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

func TestGBKSubtitleIsDecoded(t *testing.T) {
	// Windows editors save Chinese subtitles as "ANSI" (GBK); rejecting them
	// sends users off to convert files by hand.
	gbk := func(text string) []byte {
		t.Helper()
		encoded, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return encoded
	}
	srt := "1\r\n00:00:01,000 --> 00:00:02,000\r\n中文字幕\r\n"
	got, err := decodeSubtitle(gbk(srt))
	if err != nil || !strings.Contains(got, "中文字幕") {
		t.Fatalf("gbk srt = %q, %v", got, err)
	}

	script := "[V4 Styles]\nFormat: Name, Alignment\nStyle: Default,6\n[Events]\n" +
		"Format: Marked,Start,End,Style,Name,MarginL,MarginR,MarginV,Effect,Text\n" +
		"Dialogue: Marked=1,0:00:01.20,0:00:04.00,Default,,0,0,0,,中文字幕\\N第二行"
	dir := t.TempDir()
	if err := SaveSubtitle(context.Background(), dir, "中文字幕.ass", bytes.NewReader(gbk(script))); err != nil {
		t.Fatal(err)
	}
	ass, err := os.ReadFile(filepath.Join(dir, "subtitles.ass"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ass), "中文字幕\\N第二行") {
		t.Fatalf("gbk script lost its text: %s", ass)
	}

	// Bytes that no accepted encoding maps are still refused.
	if _, err := decodeSubtitle([]byte{0xff, 0xff, 0xff, 0xff}); err == nil {
		t.Fatal("accepted undecodable bytes")
	}
}

func TestStyledSubtitleSkipsZeroDurationEffects(t *testing.T) {
	const header = "[Events]\nFormat: " + eventFormat + "\n"
	const effect = "Dialogue: 0,1:48:00.21,1:48:00.21,Default,,0,0,0,,{\\move(10,20,30,20)}█\n"
	const visible = "Dialogue: 0,1:48:00.21,1:48:00.22,Default,,0,0,0,,{\\b1}字幕, text\n"
	got, err := prepareScript(header + effect + visible)
	if err != nil || strings.TrimSpace(got) != strings.TrimSpace(header+visible) {
		t.Fatalf("unexpected script %q, %v", got, err)
	}
	if _, err := prepareScript(header + effect); err == nil {
		t.Fatal("accepted a script without visible dialogue")
	}
	invalid := strings.Replace(effect, "1:48:00.21", "bad", 2)
	if _, err := prepareScript(header + invalid + visible); err == nil {
		t.Fatal("skipped malformed timestamps")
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
