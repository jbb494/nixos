// fakephone plays the phone's part for testing: it encodes ffmpeg's test pattern to H.264 and streams it to
// phonecam over the same WebSocket + WebRTC protocol as the web app.
package main

import (
	"flag"
	"io"
	"log"
	"os"
	"os/exec"
	"time"

	"github.com/gorilla/websocket"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/pion/webrtc/v4/pkg/media/h264reader"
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
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		log.Fatal(err)
	}
	track, _ := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
		SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f"}, "video", "fake")
	if _, err := pc.AddTransceiverFromTrack(track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly}); err != nil {
		log.Fatal(err)
	}
	connected := make(chan struct{})
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		log.Printf("connection %s", s)
		if s == webrtc.PeerConnectionStateConnected {
			close(connected)
		}
	})
	offer, _ := pc.CreateOffer(nil)
	g := webrtc.GatheringCompletePromise(pc)
	pc.SetLocalDescription(offer)
	<-g
	conn.WriteJSON(map[string]string{"type": "offer", "sdp": pc.LocalDescription().SDP})
	for {
		var m struct{ Type, SDP string }
		if err := conn.ReadJSON(&m); err != nil {
			log.Fatal(err)
		}
		log.Printf("got %s", m.Type)
		if m.Type == "answer" {
			if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: m.SDP}); err != nil {
				log.Fatal(err)
			}
			break
		}
	}
	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		log.Fatal("no connection after 10 s")
	}

	enc := exec.Command("ffmpeg", "-loglevel", "error", "-re", "-f", "lavfi", "-i", "testsrc2=size="+*size+":rate=30",
		"-t", "60", "-c:v", "libx264", "-profile:v", "baseline", "-tune", "zerolatency", "-x264-params", "sliced-threads=0", "-g", "60", "-b:v", "4M",
		"-bsf:v", "h264_mp4toannexb", "-f", "h264", "pipe:1")
	enc.Stderr = os.Stderr
	out, _ := enc.StdoutPipe()
	enc.Start()
	defer enc.Process.Kill()
	r, _ := h264reader.NewReader(out)
	deadline := time.Now().Add(time.Duration(*secs) * time.Second)
	frames := 0
	for time.Now().Before(deadline) {
		nal, err := r.NextNAL()
		if err == io.EOF {
			break
		} else if err != nil {
			log.Fatal(err)
		}
		d := time.Duration(0)
		if nal.UnitType == h264reader.NalUnitTypeCodedSliceNonIdr || nal.UnitType == h264reader.NalUnitTypeCodedSliceIdr {
			d = time.Second / 30
			frames++
		}
		track.WriteSample(media.Sample{Data: nal.Data, Duration: d})
	}
	log.Printf("sent %d frames", frames)
	conn.WriteJSON(map[string]string{"type": "stop"})
	time.Sleep(300 * time.Millisecond)
	pc.Close()
}
