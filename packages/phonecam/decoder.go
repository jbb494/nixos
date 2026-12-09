package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
)

// decoder turns the phone's H.264 (Annex B) into raw yuv420p frames at the device's size. The picture is
// scaled to fit and centred (a portrait phone gets side bars); a resolution change mid-stream (the phone
// rotated) reconfigures the filter on its own.
type decoder struct {
	cmd *exec.Cmd
	in  io.WriteCloser
}

func startDecoder(cfg config, onFrame func([]byte)) (*decoder, error) {
	w, h := cfg.width, cfg.height
	vf := fmt.Sprintf("scale=%d:%d:force_original_aspect_ratio=decrease:flags=bilinear,pad=%d:%d:(ow-iw)/2:(oh-ih)/2,format=yuv420p", w, h, w, h)
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-nostdin",
		// Lowest latency: no input buffering or probing, one decoding thread (frame threads add a frame each).
		"-fflags", "nobuffer", "-flags", "low_delay", "-probesize", "32", "-analyzeduration", "0", "-threads", "1",
		"-f", "h264", "-i", "pipe:0",
		"-vf", vf, "-fps_mode", "passthrough", "-f", "rawvideo", "-pix_fmt", "yuv420p", "pipe:1")
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // never outlive phonecam
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	size := w * h * 3 / 2
	go func() {
		r := bufio.NewReaderSize(out, size)
		for {
			f := make([]byte, size)
			if _, err := io.ReadFull(r, f); err != nil {
				return
			}
			onFrame(f)
		}
	}()
	return &decoder{cmd: cmd, in: in}, nil
}

func (d *decoder) write(b []byte) error {
	_, err := d.in.Write(b)
	return err
}

func (d *decoder) close() {
	d.in.Close()
	d.cmd.Process.Kill()
	d.cmd.Wait()
}
