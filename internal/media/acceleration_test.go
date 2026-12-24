package media

import (
	"strings"
	"testing"
)

func TestAMFStreamArgs(t *testing.T) {
	for _, tc := range []struct {
		mode, input, filter string
		gpuFrames           bool
	}{
		{"d3d11", "-init_hw_device d3d11va=amd:,vendor_id=0x1002 -hwaccel d3d11va -hwaccel_device amd -hwaccel_output_format d3d11", "scale_d3d11=1280:720,setsar=1", true},
		{"amf", "-hwaccel amf -hwaccel_output_format amf", "vpp_amf=1280:720,setsar=1", true},
		{"d3d11-cpu", "-hwaccel_output_format d3d11", "hwdownload,format=nv12,scale=1280:720", false},
		{"", "", "scale=1280:720", false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			info := QualityInfo{Transcoder: Transcoder{"h264_amf", tc.mode}, Audio: true, AudioBitrate: 128000}
			args := strings.Join(streamArgs("sample.mp4", info, sample720, 34.5, 0), " ")
			for _, want := range []string{
				tc.input + " -ss 34.500000 -f mov -i sample.mp4 -ss 0",
				"-c:a copy", "-vf " + tc.filter + " -fps_mode passthrough", "-c:v h264_amf -b:v 1840000", "-bf 0", "-forced_idr 1", "-force_key_frames expr:gte(t,n_forced*4)",
			} {
				if !strings.Contains(args, want) {
					t.Errorf("missing %q in %s", want, args)
				}
			}
			if strings.Contains(args, "-pix_fmt yuv420p") == tc.gpuFrames {
				t.Errorf("incorrect pixel format for %s", args)
			}
			info.Encoder = "libx264"
			args = strings.Join(streamArgs("sample.mp4", info, sample720, 34.5, 0), " ")
			if strings.Contains(args, "-hwaccel") || !strings.Contains(args, "-vf scale=1280:720 ") || strings.Contains(args, "-forced_idr") {
				t.Fatal(args)
			}
		})
	}
}

func TestEncoderRejectsMissingKeyframes(t *testing.T) {
	if checkProbeFragment(Fragment{Seq: 1, Start: 0, End: 4.033}, nil) != nil || checkProbeFragment(Fragment{Seq: 2, Start: 4, End: 12}, nil) == nil {
		t.Fatal("encoder must honor forced segment boundaries")
	}
}
