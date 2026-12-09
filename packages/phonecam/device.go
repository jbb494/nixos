package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// sink is the one long-lived writer of the loopback device. It must never stop while phonecam runs: with
// exclusive_caps=1 the device only shows up as a camera in apps while a writer holds it, and a consumer's
// stream breaks if the format changes. So the phone's frames and the placeholder go through the same
// ffmpeg, at one fixed size and pixel format.
type sink struct {
	cmd       *exec.Cmd
	in        io.WriteCloser
	frames    chan []byte
	frameSize int

	mu        sync.Mutex
	live      bool // a phone session is running (frames are expected)
	lastFrame time.Time
}

func startSink(cfg config) (*sink, error) {
	cmd := exec.Command("ffmpeg", "-loglevel", "error", "-nostdin",
		"-f", "rawvideo", "-pix_fmt", "yuv420p", "-s", fmt.Sprintf("%dx%d", cfg.width, cfg.height),
		"-r", strconv.Itoa(cfg.fps), "-i", "-",
		"-f", "v4l2", "-pix_fmt", "yuv420p", cfg.device)
	cmd.Stderr = os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL} // never outlive phonecam
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &sink{cmd: cmd, in: in, frames: make(chan []byte, 2), frameSize: cfg.width * cfg.height * 3 / 2}
	return s, nil
}

// submit hands over a decoded frame; if the writer is behind, the frame is dropped (latency over smoothness).
func (s *sink) submit(f []byte) {
	select {
	case s.frames <- f:
	default:
	}
}

func (s *sink) setLive(live bool) {
	s.mu.Lock()
	s.live = live
	s.mu.Unlock()
}

// run writes frames until ffmpeg dies. Without fresh frames it repeats the last one for a moment (a
// network hiccup), then falls back to the placeholder, which is written at a low rate to keep the device
// alive for its consumers.
func (s *sink) run(waiting, lost []byte) error {
	const idleEvery = 100 * time.Millisecond
	const holdLast = 3 * time.Second
	var last []byte
	var lastAt time.Time
	t := time.NewTimer(idleEvery)
	for {
		var out []byte
		select {
		case f := <-s.frames:
			out, last, lastAt = f, f, time.Now()
			s.mu.Lock()
			s.lastFrame = lastAt
			s.mu.Unlock()
		case <-t.C:
			s.mu.Lock()
			live := s.live
			s.mu.Unlock()
			switch {
			case live && last != nil && time.Since(lastAt) < holdLast:
				out = last
			case live && last != nil:
				out = lost
			default:
				out, last = waiting, nil
			}
		}
		if !t.Stop() {
			select {
			case <-t.C:
			default:
			}
		}
		t.Reset(idleEvery)
		if _, err := s.in.Write(out); err != nil {
			return fmt.Errorf("writing to %s: %w", "the device", err)
		}
	}
}

func (s *sink) receiving() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live && time.Since(s.lastFrame) < time.Second
}

// watchConsumers reports, on every change, whether some other process has the device open. inotify wakes
// it the moment the device is opened or closed; /proc then says who holds it (a rescan every 2 s covers
// anything inotify missed). The same approach as clean-cam.
func watchConsumers(device string, exclude func() map[int]bool, changed func(inUse bool)) error {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return err
	}
	if _, err := unix.InotifyAddWatch(fd, device, unix.IN_OPEN|unix.IN_CLOSE); err != nil {
		return fmt.Errorf("inotify on %s: %w", device, err)
	}
	target, _ := filepath.EvalSymlinks(device)
	buf := make([]byte, 4096)
	inUse := false
	for {
		pfd := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		if _, err := unix.Poll(pfd, 2000); err != nil && err != unix.EINTR {
			return err
		}
		for {
			if n, _ := unix.Read(fd, buf); n <= 0 {
				break
			}
		}
		now := len(consumers(target, exclude())) > 0
		if now != inUse {
			inUse = now
			changed(inUse)
		}
	}
}

func consumers(target string, exclude map[int]bool) []int {
	var found []int
	procs, _ := os.ReadDir("/proc")
	for _, p := range procs {
		pid, err := strconv.Atoi(p.Name())
		if err != nil || exclude[pid] {
			continue
		}
		fds, err := os.ReadDir("/proc/" + p.Name() + "/fd")
		if err != nil {
			continue
		}
		for _, f := range fds {
			if l, err := os.Readlink("/proc/" + p.Name() + "/fd/" + f.Name()); err == nil && l == target {
				found = append(found, pid)
				break
			}
		}
	}
	return found
}

func waitForDevice(device string) {
	for {
		if _, err := os.Stat(device); err == nil {
			return
		}
		log.Printf("waiting for %s (is the v4l2loopback module loaded with it?)", device)
		time.Sleep(5 * time.Second)
	}
}
