package media

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"inbetween/internal/httpx"
)

const eventFormat = "Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text"
const legacyStyles = "Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, TertiaryColour, BackColour, Bold, Italic, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, AlphaLevel, Encoding"

var assTime = regexp.MustCompile(`^(\d{1,4}):([0-5]\d):([0-5]\d)\.(\d{1,3})$`)

func scriptTime(s string) (float64, bool) {
	fields := assTime.FindStringSubmatch(strings.TrimSpace(s))
	if fields == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(fields[1])
	m, _ := strconv.Atoi(fields[2])
	sec, _ := strconv.ParseFloat(fields[3]+"."+fields[4], 64)
	return float64(h*3600+m*60) + sec, true
}

func scriptFields(s string) []string {
	fields := strings.Split(s, ",")
	for i := range fields {
		fields[i] = strings.ToLower(strings.TrimSpace(fields[i]))
	}
	return fields
}

// Normalize SSA v4's numpad alignment and Marked field for the ASS renderer.
// Preserve dialogue text, override tags, comma-containing lines and style names.
func prepareScript(text string) (string, error) {
	var out strings.Builder
	var section string
	var legacy, hasEventFormat, hasStyleFormat bool
	var events, styles []string
	count := 0
	for n, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]") {
			section = strings.ToLower(trim)
			switch section {
			case "[v4 styles]":
				legacy, hasStyleFormat = true, false
				styles = scriptFields(legacyStyles)
				line = "[V4+ Styles]"
			case "[events]":
				hasEventFormat = false
				events = scriptFields(eventFormat)
			}
		}
		key, value, _ := strings.Cut(trim, ":")
		key = strings.ToLower(strings.TrimSpace(key))
		switch {
		case section == "[v4 styles]" && key == "format":
			styles = scriptFields(value)
			hasStyleFormat = true
		case section == "[v4 styles]" && key == "style":
			if !hasStyleFormat {
				out.WriteString("Format: " + legacyStyles + "\n")
				hasStyleFormat = true
			}
			fields := strings.Split(strings.TrimSpace(value), ",")
			if i := slices.Index(styles, "alignment"); i >= 0 && i < len(fields) {
				a, _ := strconv.Atoi(strings.TrimSpace(fields[i]))
				switch a {
				case 5, 6, 7:
					fields[i] = strconv.Itoa(a + 2)
				case 9, 10, 11:
					fields[i] = strconv.Itoa(a - 5)
				}
			}
			line = "Style: " + strings.Join(fields, ",")
		case section == "[events]" && key == "format":
			events = scriptFields(value)
			if i := slices.Index(events, "marked"); i >= 0 {
				fields := strings.Split(strings.TrimSpace(value), ",")
				fields[i] = "Layer"
				line = "Format: " + strings.Join(fields, ",")
			}
			hasEventFormat = true
		case section == "[events]" && key == "comment":
			continue
		case section == "[events]" && key == "dialogue":
			if !hasEventFormat {
				out.WriteString("Format: " + eventFormat + "\n")
				hasEventFormat = true
			}
			fields := strings.SplitN(strings.TrimSpace(value), ",", len(events))
			i, j := slices.Index(events, "start"), slices.Index(events, "end")
			if len(fields) != len(events) || i < 0 || j < 0 || events[len(events)-1] != "text" {
				return "", httpx.InputError(fmt.Sprintf("第 %d 行字幕与 Events 字段格式不符。", n+1))
			}
			a, okA := scriptTime(fields[i])
			b, okB := scriptTime(fields[j])
			if !okA || !okB || b < a {
				return "", httpx.InputError(fmt.Sprintf("第 %d 行字幕的起止时间有误。", n+1))
			}
			// Some ASS effects include a zero-duration step with no frame to display.
			if b == a {
				continue
			}
			if i := slices.Index(events, "marked"); i >= 0 {
				fields[i] = "0"
			} else if legacy && strings.HasPrefix(strings.ToLower(strings.TrimSpace(fields[0])), "marked=") {
				fields[0] = "0"
			}
			line = "Dialogue: " + strings.Join(fields, ",")
			count++
		}
		out.WriteString(line + "\n")
	}
	if count == 0 {
		return "", httpx.InputError("ASS / SSA 字幕的 Events 段中没有有效的 Dialogue 台词。")
	}
	return out.String(), nil
}
