package blebridge

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"votacao-ipb/internal/bleproto"
)

func TestCoexistenciaBLEeRedeLocal(t *testing.T) {
	dir := t.TempDir()
	mesa := NewSession()
	delegadoBLE := NewSession()
	defer mesa.Stop()
	defer delegadoBLE.Stop()

	// 1) Inicia Mesa + ativa Rede Local (HTTP/LAN) sobre o mesmo SQLite.
	start := mesa.StartBoard(dir)
	if !start.OK {
		t.Fatalf("StartBoard falhou: %s", start.Error)
	}
	lan := mesa.StartLAN("127.0.0.1:0", "127.0.0.1")
	if !lan.OK || lan.State.Lan == nil || !lan.State.Lan.Running {
		t.Fatalf("StartLAN falhou: %+v", lan)
	}
	if len(lan.State.Lan.PIN) != 4 {
		t.Fatalf("esperava PIN de 4 dígitos, veio %q", lan.State.Lan.PIN)
	}
	baseURL := lan.State.Lan.URL

	// 2) Verifica que o servidor web e o Telão (/screen) respondem na rede local.
	resp, err := http.Get(baseURL + "/screen")
	if err != nil {
		t.Fatalf("GET /screen falhou: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(bodyBytes), "Federação de UMPs") {
		t.Fatalf("/screen inesperado: status=%d len=%d", resp.StatusCode, len(bodyBytes))
	}

	// 3) Conecta um Delegado via BLE e vota pelo Bluetooth (token 0).
	delegadoBLE.StartVoter(mesa.State().PairingURI)
	nodes := map[string]*Session{"mesa": mesa, "delegado": delegadoBLE}
	var q []queuedFrame
	q = append(q, toQueue("mesa", mesa.PeerConnected("delegado", 185).Send)...)
	q = append(q, toQueue("delegado", delegadoBLE.PeerConnected("mesa", 185).Send)...)
	entregaEmMalha(t, nodes, q)

	tokBLE := start.State.SpikeTokens[0].Token
	candID := delegadoBLE.State().Cedula.Votaveis[0].ElectorID
	vBLE := delegadoBLE.CastVote(tokBLE, bleproto.VoteCandidato, candID)
	entregaEmMalha(t, nodes, toQueue("delegado", vBLE.Send))
	if mesa.State().Anuncio.VotaramCount != 1 {
		t.Fatalf("esperava 1 voto após BLE, contou %d", mesa.State().Anuncio.VotaramCount)
	}

	// 4) Um segundo Delegado (sem app!) vota pelo navegador via HTTP POST na rede local (token 1)!
	tokWeb := start.State.SpikeTokens[1].Token
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	loginResp, err := client.PostForm(baseURL+"/delegado/login", url.Values{"token": {tokWeb}})
	if err != nil {
		t.Fatalf("POST /delegado/login falhou: %v", err)
	}
	cookies := loginResp.Cookies()
	loginResp.Body.Close()
	if len(cookies) == 0 {
		t.Fatalf("esperava cookie de sessão do delegado web")
	}

	form := url.Values{
		"round_id": {"1"},
		"choice":   {"branco"},
	}
	voteReq, _ := http.NewRequest("POST", baseURL+"/vote", strings.NewReader(form.Encode()))
	voteReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		voteReq.AddCookie(c)
	}
	voteResp, err := client.Do(voteReq)
	if err != nil {
		t.Fatalf("POST /vote via LAN falhou: %v", err)
	}
	voteResp.Body.Close()

	// 5) TickRetransmit na Mesa detecta a mutação Web e sincroniza o progresso (2 votos) para os pares BLE!
	tick := mesa.TickRetransmit()
	if !tick.OK || len(tick.Send) == 0 {
		t.Fatalf("esperava broadcast BLE após voto via Rede Local: %+v", tick)
	}
	entregaEmMalha(t, nodes, toQueue("mesa", tick.Send))
	if delegadoBLE.State().Anuncio.VotaramCount != 2 {
		t.Fatalf("delegado BLE deveria ver 2 votos (1 BLE + 1 Wi-Fi/Web), viu %d",
			delegadoBLE.State().Anuncio.VotaramCount)
	}

	// 6) Desliga LAN sem derrubar a sessão BLE.
	if stop := mesa.StopLAN(); !stop.OK || stop.State.Lan.Running {
		t.Fatalf("StopLAN falhou: %+v", stop)
	}
	if mesa.State().Role != RoleBoard {
		t.Fatalf("sessão BLE deveria continuar ativa após StopLAN")
	}
}
