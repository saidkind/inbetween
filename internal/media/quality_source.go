package media

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"inbetween/internal/httpx"
)

// The scaler in newer FFmpeg builds can map PQ/HLG directly to SDR. For
// older builds use zimg to linearize before applying the float tonemapper.
var hdrMapper = sync.OnceValue(func() string {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	help, _ := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-h", "filter=scale").CombinedOutput()
	if strings.Contains(string(help), "out_transfer") && strings.Contains(string(help), "perceptual tone mapping") {
		return "scale"
	}
	filters, _ := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-filters").Output()
	if strings.Contains(string(filters), " zscale ") && strings.Contains(string(filters), " tonemap ") {
		return "zscale"
	}
	return ""
})

func (info QualityInfo) sdrFilter(size string) string {
	trc, code := "smpte2084", "16"
	if info.HDR == "HLG" {
		trc, code = "arib-std-b67", "18"
	}
	var f string
	if info.toneMap == "zscale" {
		f = "zscale=" + size + ":pin=9:min=9:tin=" + code + ":t=linear:npl=100,format=gbrpf32le,zscale=p=bt709,tonemap=mobius:desat=2,zscale=t=bt709:m=bt709:r=limited"
	} else {
		f = "scale=" + size + ":in_color_matrix=bt2020:in_primaries=bt2020:in_transfer=" + trc +
			":out_color_matrix=bt709:out_primaries=bt709:out_transfer=bt709:out_range=tv:intent=perceptual"
	}
	return f + ",format=yuv420p,sidedata=delete:MASTERING_DISPLAY_METADATA,sidedata=delete:CONTENT_LIGHT_LEVEL,sidedata=delete:DYNAMIC_HDR_PLUS"
}

func amdInput(accel string) []string {
	if accel == "amf" {
		return []string{"-hwaccel", "amf", "-hwaccel_output_format", "amf"}
	}
	return []string{"-init_hw_device", "d3d11va=amd:,vendor_id=0x1002", "-hwaccel", "d3d11va", "-hwaccel_device", "amd", "-hwaccel_output_format", "d3d11"}
}

func (info QualityInfo) filters(q Quality) ([]string, string, bool) {
	size := fmt.Sprintf("%d:%d", q.Width, q.Height)
	pixels := "nv12"
	if info.BitDepth == 10 {
		pixels = "p010le"
	}
	var input []string
	var gpu, download string
	switch info.Encoder {
	case "h264_videotoolbox":
		if info.Acceleration == "vt" {
			input = []string{"-hwaccel", "videotoolbox", "-hwaccel_output_format", "videotoolbox_vld"}
			gpu = "scale_vt=" + size
		}
	case "h264_amf":
		switch info.Acceleration {
		case "d3d11", "d3d11-cpu":
			input = amdInput(info.Acceleration)
			if info.Acceleration == "d3d11" {
				gpu = "scale_d3d11=" + size
			} else {
				download = "hwdownload,format=" + pixels + ","
			}
		case "amf":
			input = amdInput(info.Acceleration)
			gpu = "vpp_amf=" + size
		}
	}
	if gpu != "" {
		// Keep all ten bits up to the tone mapper. For ordinary SDR, AMF
		// can convert to NV12 on the device, while scale_vt retains P010.
		if info.HDR == "" && (info.BitDepth != 10 || info.Encoder == "h264_amf") {
			if info.BitDepth == 10 {
				gpu += ":format=nv12"
			}
			return input, gpu + ",setsar=1", true
		}
		download = gpu + ",hwdownload,format=" + pixels + ","
	}
	if info.HDR != "" {
		return input, download + info.sdrFilter(size), false
	}
	return input, download + "scale=" + size, false
}

// Probe the real decoder, scaler and encoder together. A successful H.264
// encoder probe by itself says nothing about decoding a 4K Main 10 movie.
func sourceTranscoders(ctx context.Context) []Transcoder {
	var result []Transcoder
	list, _ := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-encoders").Output()
	add := func(name string, modes ...string) {
		if strings.Contains(string(list), " "+name+" ") {
			for _, m := range modes {
				result = append(result, Transcoder{name, m})
			}
		}
	}
	switch runtime.GOOS {
	case "darwin":
		add("h264_videotoolbox", "vt", "")
	case "windows":
		add("h264_amf", "d3d11", "amf", "d3d11-cpu", "")
	default:
		add("h264_amf", "")
	}
	add("h264_nvenc", "")
	add("h264_qsv", "")
	add("libx264", "")
	return result
}

func probeSource(ctx context.Context, path string, info *QualityInfo) error {
	sample := min(8.0, info.Duration)
	choices := sourceTranscoders(ctx)
	return selectSource(ctx, info, choices, func(t Transcoder, q Quality) (float64, error) {
		trial := *info
		trial.Transcoder = t
		// Include setup and muxing in the speed measurement, but not time
		// spent waiting for another viewer to free a conversion slot.
		elapsed, err := encodeRange(ctx, path, trial, q, 0, sample, checkProbeFragment)
		if err != nil {
			return 0, err
		}
		return sample / elapsed.Seconds(), nil
	})
}

func selectSource(ctx context.Context, info *QualityInfo, choices []Transcoder, probe func(Transcoder, Quality) (float64, error)) error {
	for _, t := range choices {
		for i := 1; i < len(info.Options); i++ {
			q := info.Options[i]
			if i > 1 && q.Width == info.Options[i-1].Width && q.Height == info.Options[i-1].Height {
				continue
			}
			speed, err := probe(t, q)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, ErrEncoderBusy) {
				return httpx.Problem{Status: 429, Message: "服务器正在处理其他影片，请稍后重新检测画质。"}
			}
			if err != nil && !errors.Is(err, context.DeadlineExceeded) {
				break
			}
			if err == nil && speed >= 1.3 {
				info.Transcoder = t
				if i > 1 {
					info.Note = "较高分辨率未通过实时测速，已隐藏相应档位。"
					info.Options = append(info.Options[:1:1], info.Options[i:]...)
				}
				return nil
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	info.Reason = "这部影片未通过实时转码速度或分片校验，仍可使用原画。"
	return nil
}
