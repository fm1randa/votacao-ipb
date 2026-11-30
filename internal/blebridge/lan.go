package blebridge

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"strings"
	"time"

	"votacao-ipb/internal/store"
	"votacao-ipb/internal/web"
)

const settingBoardPINPlain = "lan_pin_display"

// LanSnapshot informa o estado do servidor HTTP na rede local (Wi-Fi/LAN) que
// coexiste sobre o mesmo *store.Store da sessão BLE (ADR-0016).
type LanSnapshot struct {
	Running   bool   `json:"running"`
	URL       string `json:"url"`
	ScreenURL string `json:"screen_url"`
	BoardURL  string `json:"board_url"`
	PIN       string `json:"pin"`
	Port      int    `json:"port"`
	Host      string `json:"host"`
}

type lanHandle struct {
	webSrv  *web.Server
	httpSrv *http.Server
	ln      net.Listener
	port    int
	host    string
	pin     string
}

// StartLAN sobe o servidor HTTP/SSE (internal/web) sobre o MESMO *store.Store
// da Mesa ativa, permitindo que navegadores (quem não instalou o app) e o
// Telão (/screen) participem simultaneamente com os aparelhos via Bluetooth.
func (s *Session) StartLAN(addr, host string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("abra uma eleição na Mesa antes de ativar a rede local")
	}
	if s.lanSrv != nil {
		return s.okResultLocked(nil)
	}

	addr = strings.TrimSpace(addr)
	if addr == "" {
		addr = ":8090"
	}
	host = strings.TrimSpace(host)

	ctx := context.Background()
	pin, err := ensureLANPIN(ctx, s.st)
	if err != nil {
		return s.errResultLocked(fmt.Sprintf("falha ao configurar PIN da Mesa: %v", err))
	}

	mgr, err := store.OpenElections(s.dataDir)
	if err != nil {
		return s.errResultLocked(fmt.Sprintf("falha ao abrir gerenciador para LAN: %v", err))
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil && addr != ":0" {
		// Se :8090 estiver ocupada, tenta porta livre automaticamente.
		ln, err = net.Listen("tcp", ":0")
	}
	if err != nil {
		return s.errResultLocked(fmt.Sprintf("falha ao abrir porta HTTP local: %v", err))
	}
	actualPort := ln.Addr().(*net.TCPAddr).Port
	actualAddr := fmt.Sprintf(":%d", actualPort)

	ws, err := web.New(mgr, s.st, actualAddr, host)
	if err != nil {
		_ = ln.Close()
		return s.errResultLocked(fmt.Sprintf("falha ao iniciar servidor web: %v", err))
	}
	ws.SetOnMutation(func() {
		s.webDirty.Store(true)
	})

	hs := &http.Server{
		Handler:           ws.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	h := &lanHandle{
		webSrv:  ws,
		httpSrv: hs,
		ln:      ln,
		port:    actualPort,
		host:    host,
		pin:     pin,
	}
	s.lanSrv = h
	s.lanWeb.Store(ws)

	go func() {
		_ = hs.Serve(ln)
	}()

	s.logLocked("Rede local (Wi-Fi) ativa em %s (Telão: %s/screen · PIN: %s)",
		ws.BaseURL(), ws.BaseURL(), pin)
	return s.okResultLocked(nil)
}

// StopLAN desliga o servidor HTTP da rede local mantendo a sessão BLE intacta.
func (s *Session) StopLAN() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lanSrv != nil {
		s.stopLANLocked()
		s.logLocked("Rede local (Wi-Fi) desativada")
	}
	return s.okResultLocked(nil)
}

func (s *Session) stopLANLocked() {
	h := s.lanSrv
	if h == nil {
		return
	}
	s.lanSrv = nil
	s.lanWeb.Store(nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	go func() {
		defer cancel()
		_ = h.httpSrv.Shutdown(ctx)
		_ = h.ln.Close()
	}()
}

func (s *Session) broadcastWebIfRunning() {
	if ws := s.lanWeb.Load(); ws != nil {
		ws.Broadcast()
	}
}

func (s *Session) broadcastWebIfRunningLocked() {
	s.broadcastWebIfRunning()
}

func (s *Session) lanSnapshotLocked() *LanSnapshot {
	if s.lanSrv == nil {
		return &LanSnapshot{Running: false, Port: 8090}
	}
	base := s.lanSrv.webSrv.BaseURL()
	host := s.lanSrv.host
	if host == "" {
		host = web.LanIP()
	}
	return &LanSnapshot{
		Running:   true,
		URL:       base,
		ScreenURL: base + "/screen",
		BoardURL:  base + "/board",
		PIN:       s.lanSrv.pin,
		Port:      s.lanSrv.port,
		Host:      host,
	}
}

func ensureLANPIN(ctx context.Context, st *store.Store) (string, error) {
	if saved, err := st.GetSetting(ctx, settingBoardPINPlain); err == nil && len(saved) >= 4 {
		if hash, err := st.PINHash(ctx); err == nil && hash != "" {
			return saved, nil
		}
	}
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return "", err
	}
	pin := fmt.Sprintf("%04d", n.Int64())
	if err := st.SetPIN(ctx, pin); err != nil {
		return "", err
	}
	_ = st.SetSetting(ctx, settingBoardPINPlain, pin)
	return pin, nil
}
