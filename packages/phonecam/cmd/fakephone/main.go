// fakephone plays the phone's part for testing: it encodes ffmpeg's test pattern to H.264 and streams it to
// phonecam over the same WebSocket protocol as the web app.
package main

import (
	"flag"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

func main() {
	url := flag.String("ws", "ws://127.0.0.1:18480/ws", "phonecam's WebSocket")
	size := flag.String("size", "1280x720", "test pattern size (try 720x1280 for a portrait phone)")
	secs := flag.Int("seconds", 10, "how long to stream")
	flag.Parse()

	conn, _, err := websocket.DefaultDialer.Dial(*url, nil)
	if err != nil {
		log.Fatal(err)
	}
	go func() { // print what phonecam says
		for {
			_, m, err := conn.ReadMessage()
			if err != nil {
				return
			}
			log.Printf("phonecam: %s", m)
		}
	}()
	wh := strings.SplitN(*size, "x", 2)
	conn.WriteJSON(map[string]any{"type": "stream", "codec": "fakephone", "width": atoi(wh[0]), "height": atoi(wh[1])})

	enc := exec.Command("ffmpeg", "-loglevel", "error", "-re", "-f", "lavfi", "-i", "testsrc2=size="+*size+":rate=30",
		"-t", "60", "-c:v", "libx264", "-profile:v", "baseline", "-tune", "zerolatency", "-g", "60", "-b:v", "4M",
		"-bsf:v", "h264_mp4toannexb", "-f", "h264", "pipe:1")
	enc.Stderr = os.Stderr
	out, _ := enc.StdoutPipe()
	enc.Start()
	defer enc.Process.Kill()
	deadline := time.Now().Add(time.Duration(*secs) * time.Second)
	buf := make([]byte, 64<<10)
	sent := 0
	for time.Now().Before(deadline) {
		n, err := out.Read(buf)
		if n > 0 {
			conn.WriteMessage(websocket.BinaryMessage, buf[:n])
			sent += n
		}
		if err == io.EOF {
			break
		} else if err != nil {
			log.Fatal(err)
		}
	}
	log.Printf("sent %d KB", sent/1024)
	conn.WriteJSON(map[string]string{"type": "stop"})
	time.Sleep(300 * time.Millisecond)
	conn.Close()
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}
