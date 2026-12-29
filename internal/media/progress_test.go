package media

import (
	"testing"
	"time"
)

func TestProgressHandlesIncompleteRecordsAndEstimates(t *testing.T) {
	var got []Progress
	p := progressWriter{info: Progress{Duration: 120}, report: func(v Progress) { got = append(got, v) }}
	for _, chunk := range []string{"fps= 238.", "70\nout_time_", "us=5000000\nspeed= 2.5x\r\ntotal_size=1000\nprogre", "ss=continue\n"} {
		if n, err := p.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatal(n, err)
		}
	}
	if len(got) != 1 || got[0].FPS != 238.7 || got[0].Processed != 5 || got[0].Bytes != 1000 || got[0].Speed != 2.5 || *got[0].Percent != 4 || got[0].ETA != nil {
		t.Fatal(got)
	}
	p.info.Processed = 15
	p.publish(p.samples[0].at.Add(5 * time.Second))
	if *got[1].ETA != 53 || got[1].Speed != 2 {
		t.Fatal(got[1])
	}
	p.info.Processed = 120
	p.publish(p.samples[0].at.Add(10 * time.Second))
	if *got[2].Percent != 99 || got[2].ETA != nil {
		t.Fatal("must wait for verification", got[2])
	}
	p.info = Progress{}
	p.samples = nil
	p.Write([]byte("out_time_us=N/A\nspeed=N/A\nprogress=end\n"))
	if len(got) != 4 || got[3].Percent != nil || got[3].ETA != nil || got[3].Speed != 0 {
		t.Fatal(got)
	}
}

func TestEncoderSetupIsNotADiskError(t *testing.T) {
	var d diagnostic
	d.Write([]byte("Unknown encoder\nError opening output file video.mp4.\nError opening output files: Encoder not found"))
	if d.outputError {
		t.Fatal("encoder failure must allow fallback")
	}
	d.Write([]byte("Error opening output files: No such file or directory"))
	if !d.outputError {
		t.Fatal("missing destination should stop retries")
	}
}

func TestOutputFailureAcrossLogChunks(t *testing.T) {
	var d diagnostic
	d.Write([]byte("Error submitting a packet: No space "))
	d.Write([]byte("left on device"))
	if !d.outputError {
		t.Fatal("missing disk failure")
	}
}
