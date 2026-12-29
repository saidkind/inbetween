package media

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
)

// Each encoding attempt owns its own sample window. A software retry must
// never inherit the speed or output size of a failed GPU process.
type Progress struct {
	Acceleration string  `json:"acceleration,omitempty"`
	FPS          float64 `json:"fps,omitempty"`
	Stage        string  `json:"stage"`
	Attempt      int     `json:"attempt,omitempty"`
	Encoder      string  `json:"encoder,omitempty"`
	Codec        string  `json:"codec,omitempty"`
	Duration     float64 `json:"durationSec,omitempty"`
	Processed    float64 `json:"processedSec,omitempty"`
	Speed        float64 `json:"speed,omitempty"`
	Percent      *int    `json:"progress,omitempty"`
	ETA          *int    `json:"etaSec,omitempty"`
	Bytes        int64   `json:"outputBytes,omitempty"`
}

var ErrOutput = errors.New("影片写入失败，请检查磁盘空间和写入权限。")

type progressSample struct {
	at      time.Time
	seconds float64
}

type progressWriter struct {
	pending bytes.Buffer
	info    Progress
	samples []progressSample
	report  func(Progress)
}

func (p *progressWriter) Write(data []byte) (int, error) {
	p.pending.Write(data)
	for {
		line, err := p.pending.ReadString('\n')
		if err == io.EOF {
			if len(line) < 4096 {
				p.pending.WriteString(line)
			}
			break
		}
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "fps":
			if fps, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil && fps > 0 && fps < 1e6 {
				p.info.FPS = fps
			}
		case "out_time_us":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil && n >= 0 {
				p.info.Processed = max(p.info.Processed, float64(n)/1e6)
			}
		case "total_size":
			if n, err := strconv.ParseInt(value, 10, 64); err == nil && n >= 0 {
				p.info.Bytes = n
			}
		case "speed":
			if speed, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(value, "x")), 64); err == nil && speed > 0 && !math.IsInf(speed, 0) {
				p.info.Speed = speed
			} else {
				p.info.Speed = 0
			}
		case "progress":
			if value == "continue" || value == "end" {
				p.publish(time.Now())
			}
		}
	}
	return len(data), nil
}

func (p *progressWriter) publish(now time.Time) {
	info := p.info
	for len(p.samples) > 0 && now.Sub(p.samples[0].at) > 10*time.Second {
		p.samples = p.samples[1:]
	}
	p.samples = append(p.samples, progressSample{now, info.Processed})
	elapsed := now.Sub(p.samples[0].at).Seconds()
	if elapsed >= 2 {
		info.Speed = (info.Processed - p.samples[0].seconds) / elapsed
	}
	if info.Duration > 0 && info.Processed <= info.Duration+1 {
		pct := int(min(99, info.Processed*100/info.Duration))
		info.Percent = &pct
		if elapsed >= 2 && info.Speed > 0 && info.Processed < info.Duration {
			if sec := math.Ceil((info.Duration - info.Processed) / info.Speed); sec < 365*86400 {
				eta := int(sec)
				info.ETA = &eta
			}
		}
	}
	p.report(info)
}

func PrepareVideo(ctx context.Context, dir, filename string, keepHEVC bool) error {
	return PrepareVideoWithProgress(ctx, dir, filename, keepHEVC, func(Progress) {})
}

func mediaDuration(s string) float64 {
	d, err := strconv.ParseFloat(s, 64)
	if err != nil || !(d > 0 && d < 365*86400) {
		return 0
	}
	return d
}

var _ io.Writer = (*progressWriter)(nil)
