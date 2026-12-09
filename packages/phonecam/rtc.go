package main

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/rtcp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
)

// newAPI builds the WebRTC stack: H.264 only (the iPhone encodes it in hardware and ffmpeg decodes it
// cheaply), the default interceptors (NACK retransmissions, RTCP reports and transport-wide congestion
// feedback, which lets the phone raise its bitrate), and media on one UDP port on the Tailscale interface.
func newAPI(cfg config) (*webrtc.API, error) {
	m := &webrtc.MediaEngine{}
	fb := []webrtc.RTCPFeedback{{Type: "goog-remb"}, {Type: "ccm", Parameter: "fir"}, {Type: "nack"}, {Type: "nack", Parameter: "pli"}, {Type: "transport-cc"}}
	for i, profile := range []string{"640c1f", "42e01f", "42001f", "4d001f"} {
		if err := m.RegisterCodec(webrtc.RTPCodecParameters{
			RTPCodecCapability: webrtc.RTPCodecCapability{
				MimeType: webrtc.MimeTypeH264, ClockRate: 90000,
				SDPFmtpLine:  "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=" + profile,
				RTCPFeedback: fb,
			},
			PayloadType: webrtc.PayloadType(102 + 2*i),
		}, webrtc.RTPCodecTypeVideo); err != nil {
			return nil, err
		}
	}
	ir := &interceptor.Registry{}
	if err := webrtc.RegisterDefaultInterceptors(m, ir); err != nil {
		return nil, err
	}

	onIface := func(name string) bool { return name == cfg.iface }
	mux, err := ice.NewMultiUDPMuxFromPort(cfg.udpPort,
		ice.UDPMuxFromPortWithInterfaceFilter(onIface),
		ice.UDPMuxFromPortWithNetworks(ice.NetworkTypeUDP4))
	if err != nil {
		return nil, fmt.Errorf("UDP port %d on %s: %w", cfg.udpPort, cfg.iface, err)
	}
	se := webrtc.SettingEngine{}
	se.SetICEUDPMux(mux)
	se.SetInterfaceFilter(onIface)
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	// The phone's own candidates are hidden behind mDNS names that don't resolve across the tailnet; its
	// address is learned from its connectivity checks instead.
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	return webrtc.NewAPI(webrtc.WithMediaEngine(m), webrtc.WithInterceptorRegistry(ir), webrtc.WithSettingEngine(se)), nil
}

// session is one phone streaming to us.
type session struct {
	pc      *webrtc.PeerConnection
	once    sync.Once
	done    chan struct{}
	mu      sync.Mutex
	dec     *decoder
	started time.Time
}

func (s *session) close() {
	s.once.Do(func() {
		close(s.done)
		s.pc.Close()
		s.mu.Lock()
		if s.dec != nil {
			s.dec.close()
		}
		s.mu.Unlock()
	})
}

// answer accepts the phone's offer and returns our answer (with our candidates already in it, so neither
// side needs to trickle).
func (srv *server) answer(offerSDP string) (string, *session, error) {
	pc, err := srv.api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return "", nil, err
	}
	s := &session{pc: pc, done: make(chan struct{}), started: time.Now()}
	pc.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		if track.Kind() != webrtc.RTPCodecTypeVideo {
			return
		}
		log.Printf("phone: receiving %s", track.Codec().MimeType)
		srv.receive(s, track)
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		log.Printf("phone: connection %s", st)
		switch st {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			go srv.endSession(s) // not from inside pion's callback: endSession closes the connection
		}
	})
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerSDP}); err != nil {
		pc.Close()
		return "", nil, err
	}
	ans, err := pc.CreateAnswer(nil)
	if err != nil {
		pc.Close()
		return "", nil, err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(ans); err != nil {
		pc.Close()
		return "", nil, err
	}
	<-gathered
	return pc.LocalDescription().SDP, s, nil
}

// receive reassembles the phone's RTP into H.264 access units and feeds them to a decoder. A keyframe is
// requested at the start and again whenever packets were lost for good (until the next keyframe the
// picture would be corrupt).
func (srv *server) receive(s *session, track *webrtc.TrackRemote) {
	dec, err := startDecoder(srv.cfg, srv.sink.submit)
	if err != nil {
		log.Printf("decoder: %v", err)
		srv.endSession(s)
		return
	}
	s.mu.Lock()
	select {
	case <-s.done:
		s.mu.Unlock()
		dec.close()
		return
	default:
	}
	s.dec = dec
	s.mu.Unlock()

	var lastPLI time.Time
	pli := func() {
		if time.Since(lastPLI) < 500*time.Millisecond {
			return
		}
		lastPLI = time.Now()
		s.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(track.SSRC())}})
	}
	pli()
	sb := samplebuilder.New(512, &codecs.H264Packet{}, track.Codec().ClockRate)
	for {
		pkt, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		sb.Push(pkt)
		for smp := sb.Pop(); smp != nil; smp = sb.Pop() {
			if smp.PrevDroppedPackets > 0 {
				pli()
			}
			if err := dec.write(smp.Data); err != nil {
				return
			}
		}
	}
}
