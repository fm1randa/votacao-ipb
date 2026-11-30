// Package blebridge concentra o controlador de sessão BLE Mesh compartilhado
// entre os apps nativos iOS (c-archive/.xcframework) e Android (c-shared/JNI)
// no spike da Fase 2 (ADR-0016, issue #21).
//
// A camada nativa (CoreBluetooth no iOS, BluetoothGatt no Android) cuida apenas
// do rádio BLE e entrega frames crus para OnFrameReceived; este pacote executa
// toda a remontagem GATT, criptografia E2EE, deduplicação, store-and-forward,
// persistência SQLite (*store.Store) e gera os frames prontos para transmissão.
package blebridge

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"votacao-ipb/internal/bleproto"
	"votacao-ipb/internal/store"
	"votacao-ipb/internal/web"
)

const (
	RoleIdle  = "idle"
	RoleBoard = "board"
	RoleVoter = "voter"

	maxLogEntries      = 200
	retransmitInterval = 4 * time.Second
	maxRetransmitTries = 10
)

// OutboundPeer agrupa os frames GATT (base64) que a camada nativa deve enviar
// a um par específico.
type OutboundPeer struct {
	PeerID string   `json:"peer_id"`
	Frames []string `json:"frames"` // cada item é um frame GATT em base64 padrão
}

// ActionResult é o retorno JSON padronizado de todas as operações que podem
// gerar tráfego BLE ou atualizar a interface.
type ActionResult struct {
	OK          bool                `json:"ok"`
	Error       string              `json:"error,omitempty"`
	QRVote      string              `json:"qr_vote,omitempty"`       // fallback V1:... ao votar
	IssuedToken string              `json:"issued_token,omitempty"`  // token entregue no Credenciamento/Reemissão
	// Conflito: a Mesa tentou credenciar quem já entrou por Solicitação de
	// acesso (ADR-0017). A UI mostra o alerta e oferece board_reemitir_token.
	Conflito *ConflitoSolicitacaoSnapshot `json:"conflito,omitempty"`
	ReportText  string              `json:"report_text,omitempty"`   // ata/relatório pronto para compartilhar
	Elections   []ElectionListItem  `json:"elections,omitempty"`     // lista de eleições no gerenciador
	Atribuicao  *AtribuicaoSnapshot `json:"atribuicao,omitempty"`    // texto do GTSI do cargo
	Send        []OutboundPeer      `json:"send,omitempty"`
	State       StateSnapshot       `json:"state"`
}

// SpikeTokenInfo exibe um token emitido no banco do spike para facilitar testes
// físicos sem precisar digitar/exportar manualmente.
type SpikeTokenInfo struct {
	ElectorID uint32 `json:"elector_id"`
	Nome      string `json:"nome"`
	Token     string `json:"token"`
}

// PeerSnapshot descreve o estado de um link GATT conectado.
type PeerSnapshot struct {
	PeerID   string `json:"peer_id"`
	MTU      int    `json:"mtu"`
	FramesRX uint64 `json:"frames_rx"`
	FramesTX uint64 `json:"frames_tx"`
}

// PendingPairing descreve uma Mesa descoberta automaticamente via ANUNCIO_MESA
// aguardando conferência visual do SAS pelo usuário (§2.2).
type PendingPairing struct {
	ElectionID   string `json:"election_id"`
	SAS          string `json:"sas"`
	EntidadeNome string `json:"entidade_nome"`
	PairingURI   string `json:"pairing_uri"`
}

// AnuncioSnapshot é a projeção JSON do ANUNCIO_MESA para a UI nativa.
type AnuncioSnapshot struct {
	StateVer          uint32 `json:"state_ver"`
	ElectionStatus    uint8  `json:"election_status"`
	StatusLabel       string `json:"status_label"`
	AberturaDeclarada bool   `json:"abertura_declarada"`
	SolicitacoesAbertas bool `json:"solicitacoes_abertas"`
	// Fora do rol pede unidade (ou Nato): Âmbitos federados. No local, só o nome.
	ForaDoRolPedeUnidade bool `json:"fora_do_rol_pede_unidade"`
	RoundID           uint32 `json:"round_id"`
	EscrutinioNum     uint8  `json:"escrutinio_num"`
	VotaramCount      uint16 `json:"votaram_count"`
	PresentesCount    uint16 `json:"presentes_count"`
	ReceiptsVer       uint32 `json:"receipts_ver"`
	ResultVer         uint32 `json:"result_ver"`
	EntidadeNome      string `json:"entidade_nome"`
	CargoNome         string `json:"cargo_nome"`
}

// VotavelSnapshot é um candidato da cédula recebida.
type VotavelSnapshot struct {
	ElectorID uint32 `json:"elector_id"`
	Nome      string `json:"nome"`
	Unidade   string `json:"unidade"`
}

// CedulaSnapshot é a projeção JSON da CEDULA assinada.
type CedulaSnapshot struct {
	RoundID       uint32            `json:"round_id"`
	CargoNome     string            `json:"cargo_nome"`
	AtribuicaoRef string            `json:"atribuicao_ref"`
	Restrito      bool              `json:"restrito"`
	Votaveis      []VotavelSnapshot `json:"votaveis"`
}

// ResultadoLinhaSnapshot é a linha de apuração após encerramento (ADR-0001).
type ResultadoLinhaSnapshot struct {
	ElectorID uint32 `json:"elector_id"`
	Nome      string `json:"nome"`
	Unidade   string `json:"unidade"`
	Votos     uint16 `json:"votos"`
}

// ResultadoSnapshot é a projeção JSON do RESULTADO assinado pós-encerramento.
type ResultadoSnapshot struct {
	RoundID        uint32                   `json:"round_id"`
	ResultVer      uint32                   `json:"result_ver"`
	CargoNome      string                   `json:"cargo_nome"`
	EscrutinioNum  uint8                    `json:"escrutinio_num"`
	Presentes      uint16                   `json:"presentes"`
	Depositados    uint16                   `json:"depositados"`
	Limiar         uint16                   `json:"limiar"`
	Brancos        uint16                   `json:"brancos"`
	Nulos          uint16                   `json:"nulos"`
	Abstencoes     uint16                   `json:"abstencoes"`
	EleitoID       uint32                   `json:"eleito_id"`
	DesempateIdade bool                     `json:"desempate_idade"`
	Linhas         []ResultadoLinhaSnapshot `json:"linhas"`
}

// VoteTrackerSnapshot acompanha o último voto enviado pelo Delegado (inclusive
// latência fim-a-fim até receber o recibo assinado pela Mesa).
type VoteTrackerSnapshot struct {
	RoundID    uint32 `json:"round_id"`
	ReceiptID  string `json:"receipt_id"`
	Pending    bool   `json:"pending"`
	Attempts   int    `json:"attempts"`
	StatusCode int    `json:"status_code"` // -1 enquanto pendente
	StatusText string `json:"status_text"`
	LatencyMS  int64  `json:"latency_ms"` // -1 enquanto pendente
	QRVote     string `json:"qr_vote"`
}

// StatsSnapshot concentra telemetria do spike (Incógnita 3).
type StatsSnapshot struct {
	PacketsRX       uint64 `json:"packets_rx"`
	PacketsTX       uint64 `json:"packets_tx"`
	PacketsRelayed  uint64 `json:"packets_relayed"`
	FramesRX        uint64 `json:"frames_rx"`
	FramesTX        uint64 `json:"frames_tx"`
	Errors          uint64 `json:"errors"`
	HasRoundSecrets bool   `json:"has_round_secrets"` // prova visual do ADR-0013 na Mesa
}

// StateSnapshot é a fotografia completa entregue à UI iOS/Android.
type StateSnapshot struct {
	Role                string                   `json:"role"`
	ServiceUUID         string                   `json:"service_uuid"`
	CharTXUUID          string                   `json:"char_tx_uuid"`
	CharRXUUID          string                   `json:"char_rx_uuid"`
	ElectionID          string                   `json:"election_id,omitempty"`
	SAS                 string                   `json:"sas,omitempty"`
	LocalName           string                   `json:"local_name,omitempty"`
	PairingURI          string                   `json:"pairing_uri,omitempty"`
	Paired              bool                     `json:"paired"`
	PendingPairing      *PendingPairing          `json:"pending_pairing,omitempty"`
	SpikeTokens         []SpikeTokenInfo         `json:"spike_tokens,omitempty"`
	Board               *BoardManagementSnapshot `json:"board,omitempty"`
	Lan                 *LanSnapshot             `json:"lan,omitempty"`
	Anuncio             *AnuncioSnapshot         `json:"anuncio,omitempty"`
	Cedula              *CedulaSnapshot          `json:"cedula,omitempty"`
	Resultado           *ResultadoSnapshot       `json:"resultado,omitempty"`
	ResultadosHistorico []ResultadoSnapshot      `json:"resultados_historico,omitempty"`
	VoteTracker         *VoteTrackerSnapshot     `json:"vote_tracker,omitempty"`
	TokenValidation     *TokenValidationSnapshot `json:"token_validation,omitempty"`
	Rol                 []VotavelSnapshot        `json:"rol,omitempty"`         // nomes que podem pedir acesso
	Solicitacao         *SolicitacaoSnapshot     `json:"solicitacao,omitempty"` // pedido feito por este aparelho
	Peers               []PeerSnapshot           `json:"peers"`
	Stats               StatsSnapshot            `json:"stats"`
	Logs                []string                 `json:"logs"`
}

type peerLink struct {
	id         string
	mtu        int
	nextXferID uint16
	reasm      *bleproto.Reassembler
	framesRX   uint64
	framesTX   uint64
}

type pendingVoteState struct {
	payload     bleproto.VotoPayload
	receiptID   [8]byte
	sentAt      time.Time
	lastSentAt  time.Time
	attempts    int
	resolved    bool
	statusCode  uint8
	latencyMS   int64
	qrVote      string
}

type discoveredBoard struct {
	signPub      [32]byte
	encPub       [32]byte
	electionID   [4]byte
	sas          string
	entidadeNome string
	pairingURI   string
	bufferedRaw  [][]byte
}

// Session mantém o estado BLE da instância do app (uma sessão ativa por vez).
type Session struct {
	mu  sync.Mutex
	now func() time.Time

	role string

	// Estado de Mesa
	st          *store.Store
	dataDir     string
	activeFile  string
	congID      int64
	posIDs      []int64
	activePos   int
	board       *bleproto.BoardEngine
	boardDedupe *bleproto.DedupeCache
	spikeTokens []SpikeTokenInfo
	rolVerEnviado uint32

	// Servidor HTTP / Rede Local (coexistindo sobre o mesmo *store.Store)
	lanSrv   *lanHandle
	lanWeb   atomic.Pointer[web.Server]
	webDirty atomic.Bool

	// Estado de Delegado / Relay
	relay          *bleproto.RelayNode
	discovered     *discoveredBoard
	vote           *pendingVoteState
	tokenCheck     *pendingTokenCheck
	sol            *pendingSolicitacao
	resultadosHist []ResultadoSnapshot

	// Links GATT ativos
	peers map[string]*peerLink

	// Telemetria e logs
	stats StatsSnapshot
	logs  []string
}

// NewSession cria uma sessão ociosa pronta para iniciar como Mesa ou Delegado.
func NewSession() *Session {
	return &Session{
		now:   time.Now,
		role:  RoleIdle,
		peers: make(map[string]*peerLink),
	}
}

// StartBoard inicia o modo Mesa sobre um banco SQLite real em dataDir, semeando
// uma eleição de spike com 20 delegados (cédula ~1 KB para exercitar
// fragmentação GATT) e abrindo automaticamente o 1º escrutínio de Presidente.
func (s *Session) StartBoard(dataDir string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stopLocked()

	if strings.TrimSpace(dataDir) == "" {
		return s.errResultLocked("dataDir é obrigatório para iniciar a Mesa")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return s.errResultLocked(fmt.Sprintf("falha ao criar pasta de dados: %v", err))
	}

	dbPath := filepath.Join(dataDir, "ble_spike.db")
	for _, suf := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(dbPath + suf)
	}

	ctx := context.Background()
	st, err := store.Open(dbPath)
	if err != nil {
		return s.errResultLocked(fmt.Sprintf("falha ao abrir SQLite: %v", err))
	}

	congID, posIDs, tokens, err := seedSpikeElection(ctx, st)
	if err != nil {
		_ = st.Close()
		return s.errResultLocked(fmt.Sprintf("falha ao semear eleição de spike: %v", err))
	}

	keys, err := bleproto.GenerateBoardKeys()
	if err != nil {
		_ = st.Close()
		return s.errResultLocked(fmt.Sprintf("falha ao gerar chaves da Mesa: %v", err))
	}

	engine, err := bleproto.NewBoardEngineForStore(st, keys, func() {
		s.broadcastWebIfRunning()
	})
	if err != nil {
		_ = st.Close()
		return s.errResultLocked(fmt.Sprintf("falha ao criar BoardEngine: %v", err))
	}
	if err := engine.SyncFromStore(ctx); err != nil {
		_ = st.Close()
		return s.errResultLocked(fmt.Sprintf("falha no SyncFromStore inicial: %v", err))
	}

	s.role = RoleBoard
	s.st = st
	s.dataDir = dataDir
	s.activeFile = "ble_spike.db"
	s.congID = congID
	s.posIDs = posIDs
	s.activePos = 0
	s.board = engine
	s.boardDedupe = bleproto.NewDedupeCache(bleproto.DefaultDedupeSize, bleproto.DefaultDedupeTTL)
	s.spikeTokens = tokens
	s.stats = StatsSnapshot{}

	cedLen := len(engine.CedulaPacket())
	s.logLocked("Mesa iniciada: %s (SAS %s) · cédula=%dB · %d delegados",
		keys.LocalName(), bleproto.FormatSAS(keys.SAS), cedLen, 20)

	return s.okResultLocked(nil)
}

// StartVoter inicia o modo Delegado/Relay. Se pairingURI for vazia, entra em
// modo de descoberta automática com conferência visual do SAS (§2.2).
func (s *Session) StartVoter(pairingURI string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stopLocked()
	s.role = RoleVoter
	s.stats = StatsSnapshot{}

	uri := strings.TrimSpace(pairingURI)
	if uri != "" {
		signPub, encPub, err := bleproto.DecodePairingURI(uri)
		if err != nil {
			s.role = RoleIdle
			return s.errResultLocked(fmt.Sprintf("URI de pareamento inválida: %v", err))
		}
		node, err := bleproto.NewRelayNode(signPub, encPub)
		if err != nil {
			s.role = RoleIdle
			return s.errResultLocked(fmt.Sprintf("falha ao iniciar RelayNode: %v", err))
		}
		s.relay = node
		sas := bleproto.FormatSAS(bleproto.ComputeSAS(signPub, encPub))
		s.logLocked("Delegado/Relay pareado via URI: %s (SAS %s)",
			bleproto.LocalName(node.ElectionID), sas)
	} else {
		s.logLocked("Delegado/Relay iniciado em descoberta automática (aguardando ANUNCIO_MESA)")
	}

	return s.okResultLocked(nil)
}

// ConfirmPairing fixa as chaves da Mesa descoberta automaticamente após o
// usuário conferir visualmente o SAS de 4 dígitos (§2.2).
func (s *Session) ConfirmPairing() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.role != RoleVoter {
		return s.errResultLocked("sessão não está no modo Delegado/Relay")
	}
	if s.relay != nil {
		return s.okResultLocked(nil)
	}
	if s.discovered == nil {
		return s.errResultLocked("nenhuma Mesa descoberta para confirmar")
	}

	d := s.discovered
	node, err := bleproto.NewRelayNode(d.signPub, d.encPub)
	if err != nil {
		return s.errResultLocked(fmt.Sprintf("falha ao iniciar RelayNode: %v", err))
	}
	s.relay = node
	s.discovered = nil
	s.logLocked("Mesa confirmada visualmente: SAS %s (%s)", d.sas, d.entidadeNome)

	// Reprocessa os pacotes já recebidos antes da confirmação (ANUNCIO_MESA, CEDULA...).
	for _, raw := range d.bufferedRaw {
		if _, err := s.relay.HandleIncoming(raw); err != nil {
			s.logLocked("ignorado pacote do buffer inicial: %v", err)
		}
	}

	// Envia PEDIDO_SYNC a todos os pares conectados para completar estado/cédula.
	var out []OutboundPeer
	if syncRaw, err := s.relay.MakeSyncPacket(); err == nil {
		for _, peer := range s.sortedPeersLocked() {
			if ob, ok := s.encodeFramesForPeerLocked(peer, [][]byte{syncRaw}); ok {
				out = append(out, ob)
			}
		}
	}
	return s.okResultLocked(out)
}

// Stop encerra a sessão atual e fecha o SQLite se estiver no modo Mesa.
func (s *Session) Stop() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
	s.logLocked("Sessão BLE encerrada")
	return s.okResultLocked(nil)
}

func (s *Session) stopLocked() {
	s.stopLANLocked()
	if s.board != nil {
		s.board.ClearRoundSecrets()
		s.board = nil
	}
	if s.st != nil {
		_ = s.st.Close()
		s.st = nil
	}
	s.role = RoleIdle
	s.dataDir = ""
	s.activeFile = ""
	s.webDirty.Store(false)
	s.congID = 0
	s.posIDs = nil
	s.activePos = 0
	s.boardDedupe = nil
	s.spikeTokens = nil
	s.relay = nil
	s.discovered = nil
	s.vote = nil
	s.tokenCheck = nil
	s.sol = nil
	s.rolVerEnviado = 0
	s.resultadosHist = nil
	clear(s.peers)
}

// PeerConnected registra um novo link GATT pronto (serviços descobertos /
// notificações habilitadas) e devolve os frames iniciais a transmitir.
func (s *Session) PeerConnected(peerID string, mtu int) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if peerID == "" {
		return s.errResultLocked("peerID vazio")
	}
	mtu = clampMTU(mtu)
	peer := &peerLink{
		id:         peerID,
		mtu:        mtu,
		nextXferID: 1,
		reasm:      bleproto.NewReassembler(),
	}
	s.peers[peerID] = peer
	s.logLocked("Par conectado: %s (MTU=%d)", shortPeerID(peerID), mtu)

	var packets [][]byte
	switch s.role {
	case RoleBoard:
		if s.board != nil {
			if an := s.board.AnuncioPacket(); len(an) > 0 {
				packets = append(packets, an)
			}
			if ced := s.board.CedulaPacket(); len(ced) > 0 {
				packets = append(packets, ced)
			}
			if res := s.board.ResultadoPacket(); len(res) > 0 {
				packets = append(packets, res)
			}
			if rol := s.board.RolPacket(); len(rol) > 0 {
				packets = append(packets, rol)
			}
			// Envia recibos do escrutínio aberto se existirem.
			if anPkt, err := bleproto.DecodePacket(s.board.AnuncioPacket()); err == nil {
				if an, err := bleproto.UnmarshalAnuncioMesa(anPkt.Payload, &s.board.Keys().SignPub); err == nil && an.RoundID > 0 {
					if rec := s.board.RecibosPacket(an.RoundID); len(rec) > 0 {
						packets = append(packets, rec)
					}
				}
			}
		}
	case RoleVoter:
		if s.relay != nil {
			if syncRaw, err := s.relay.MakeSyncPacket(); err == nil {
				packets = append(packets, syncRaw)
			}
			// Anuncia o último ANUNCIO_MESA assinado ao novo vizinho para que
			// um delegado ainda não pareado (fora do alcance da Mesa) consiga
			// descobrir a eleição e conferir o código via este relay (multi-hop).
			if anRaw := s.relay.AnuncioRaw(); len(anRaw) > 2 {
				if anRaw[2] > 1 {
					anRaw[2]--
				}
				packets = append(packets, anRaw)
			}
		}
	}

	var out []OutboundPeer
	if ob, ok := s.encodeFramesForPeerLocked(peer, packets); ok {
		out = append(out, ob)
	}
	return s.okResultLocked(out)
}

// PeerUpdateMTU atualiza o MTU negociado de um link GATT conectado.
func (s *Session) PeerUpdateMTU(peerID string, mtu int) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	peer, ok := s.peers[peerID]
	if !ok {
		return s.okResultLocked(nil)
	}
	clamped := clampMTU(mtu)
	if peer.mtu != clamped {
		peer.mtu = clamped
		s.logLocked("MTU atualizado para %s: %dB", shortPeerID(peerID), clamped)
	}
	return s.okResultLocked(nil)
}

// PeerDisconnected remove um link GATT encerrado.
func (s *Session) PeerDisconnected(peerID string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.peers[peerID]; ok {
		delete(s.peers, peerID)
		s.logLocked("Par desconectado: %s", shortPeerID(peerID))
	}
	return s.okResultLocked(nil)
}

// OnFrameReceived entrega um frame GATT bruto recebido de peerID. Quando o
// frame completa um pacote do protocolo, executa a regra da Mesa ou do Relay e
// devolve os frames de resposta/difusão.
func (s *Session) OnFrameReceived(peerID string, frame []byte) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.role == RoleIdle {
		return s.okResultLocked(nil)
	}
	peer, ok := s.peers[peerID]
	if !ok {
		peer = &peerLink{
			id:         peerID,
			mtu:        bleproto.MinMTU,
			nextXferID: 1,
			reasm:      bleproto.NewReassembler(),
		}
		s.peers[peerID] = peer
	}

	peer.framesRX++
	s.stats.FramesRX++

	rawPacket, done, err := peer.reasm.Push(frame)
	if err != nil {
		s.stats.Errors++
		s.logLocked("Erro de frame GATT de %s: %v", shortPeerID(peerID), err)
		return s.okResultLocked(nil)
	}
	if !done {
		return s.okResultLocked(nil)
	}

	s.stats.PacketsRX++
	var out []OutboundPeer
	switch s.role {
	case RoleBoard:
		out = s.handleBoardPacketLocked(peer, rawPacket)
	case RoleVoter:
		out = s.handleVoterPacketLocked(peer, rawPacket)
	}
	return s.okResultLocked(out)
}

func (s *Session) handleBoardPacketLocked(from *peerLink, raw []byte) []OutboundPeer {
	if s.board == nil {
		return nil
	}
	pkt, err := bleproto.DecodePacket(raw)
	if err != nil {
		s.stats.Errors++
		s.logLocked("Mesa rejeitou pacote inválido (%dB): %v", len(raw), err)
		return nil
	}
	if pkt.Header.ElectionID != s.board.Keys().ElectionID {
		s.logLocked("Mesa ignorou pacote de outra eleição (%x)", pkt.Header.ElectionID)
		return nil
	}

	switch pkt.Header.Type {
	case bleproto.TypePedidoSync:
		ps, err := bleproto.UnmarshalPedidoSync(pkt.Payload)
		if err != nil {
			s.stats.Errors++
			s.logLocked("PEDIDO_SYNC inválido de %s: %v", shortPeerID(from.id), err)
			return nil
		}
		missing := s.board.HandleSync(ps)
		s.logLocked("Sync de %s (state=%d rec=%d) -> enviando %d pacote(s)",
			shortPeerID(from.id), ps.StateVer, ps.ReceiptsVer, len(missing))
		if ob, ok := s.encodeFramesForPeerLocked(from, missing); ok {
			return []OutboundPeer{ob}
		}
		return nil

	case bleproto.TypeVotoEnvelope, bleproto.TypeValidarToken, bleproto.TypeSolicitacaoAcesso:
		if s.boardDedupe.SeenOrAdd(pkt.Header.PacketID) {
			return nil
		}
		res, err := s.board.IngestPacket(context.Background(), raw)
		if err != nil {
			s.stats.Errors++
			s.logLocked("Falha na ingestão de %s: %v", shortPeerID(from.id), err)
			return nil
		}
		s.logLocked("Mesa ingeriu %s de %s -> %s (novo=%v, recibo=%x)",
			packetTypeName(res.Type), shortPeerID(from.id), receiptStatusLabel(res.Status),
			res.NewVote, res.ReceiptID[:4])

		if res.Type == bleproto.TypeSolicitacaoAcesso {
			if res.NovaSolicitacao {
				s.broadcastWebIfRunningLocked() // fila da Mesa web ao vivo
			}
			return s.broadcastLocked([][]byte{res.Resposta}, "")
		}

		var bcast [][]byte
		if rec := s.board.RecibosPacket(res.RoundID); len(rec) > 0 {
			bcast = append(bcast, rec)
		}
		if res.RoundID > 0 {
			if an := s.board.AnuncioPacket(); len(an) > 0 {
				bcast = append(bcast, an)
			}
		}
		return s.broadcastLocked(bcast, "")

	default:
		// Mesa ignora ecos de seus próprios broadcasts vindos de relays.
		return nil
	}
}

func (s *Session) handleVoterPacketLocked(from *peerLink, raw []byte) []OutboundPeer {
	pkt, err := bleproto.DecodePacket(raw)
	if err != nil {
		s.stats.Errors++
		s.logLocked("Delegado rejeitou pacote inválido (%dB): %v", len(raw), err)
		return nil
	}

	// Modo descoberta automática: captura ANUNCIO_MESA assinado e aguarda
	// confirmação visual do SAS antes de fixar as chaves (§2.2).
	if s.relay == nil {
		if pkt.Header.Type == bleproto.TypeAnuncioMesa {
			an, err := bleproto.UnmarshalAnuncioMesa(pkt.Payload, nil)
			if err != nil {
				s.stats.Errors++
				s.logLocked("ANUNCIO_MESA com assinatura inválida na descoberta: %v", err)
				return nil
			}
			eid := bleproto.ComputeElectionID(an.SignPub, an.EncPub)
			if eid != pkt.Header.ElectionID {
				s.stats.Errors++
				s.logLocked("ANUNCIO_MESA com election_id inconsistente")
				return nil
			}
			sas := bleproto.FormatSAS(bleproto.ComputeSAS(an.SignPub, an.EncPub))
			if s.discovered == nil || s.discovered.electionID != eid {
				s.discovered = &discoveredBoard{
					signPub:      an.SignPub,
					encPub:       an.EncPub,
					electionID:   eid,
					sas:          sas,
					entidadeNome: an.EntidadeNome,
					pairingURI:   bleproto.EncodePairingURI(an.SignPub, an.EncPub),
					bufferedRaw:  [][]byte{append([]byte(nil), raw...)},
				}
				s.logLocked("Mesa descoberta: %s · SAS %s (aguardando confirmação)", an.EntidadeNome, sas)
			} else {
				s.discovered.bufferedRaw = append(s.discovered.bufferedRaw, append([]byte(nil), raw...))
			}
		} else if s.discovered != nil && pkt.Header.ElectionID == s.discovered.electionID {
			if len(s.discovered.bufferedRaw) < 16 {
				s.discovered.bufferedRaw = append(s.discovered.bufferedRaw, append([]byte(nil), raw...))
			}
		}
		return nil
	}

	if pkt.Header.ElectionID != s.relay.ElectionID {
		return nil
	}

	if pkt.Header.Type == bleproto.TypePedidoSync {
		ps, err := bleproto.UnmarshalPedidoSync(pkt.Payload)
		if err != nil {
			s.stats.Errors++
			return nil
		}
		missing := s.relay.RespondToSync(ps)
		if len(missing) > 0 {
			s.logLocked("Relay sync para %s -> %d pacote(s)", shortPeerID(from.id), len(missing))
			if ob, ok := s.encodeFramesForPeerLocked(from, missing); ok {
				return []OutboundPeer{ob}
			}
		}
		return nil
	}

	relayRaw, err := s.relay.HandleIncoming(raw)
	if err != nil {
		s.stats.Errors++
		s.logLocked("Pacote %s rejeitado de %s: %v", packetTypeName(pkt.Header.Type), shortPeerID(from.id), err)
		return nil
	}

	s.logLocked("RX %s (%dB, ttl=%d) de %s", packetTypeName(pkt.Header.Type), len(raw), pkt.Header.TTL, shortPeerID(from.id))

	// Verifica se chegou recibo confirmando voto pendente ou validação de token,
	// e registra resultado assinado no histórico da sessão.
	s.checkPendingVoteReceiptLocked()
	s.checkPendingTokenValidationLocked()
	s.checkSolicitacaoLocked()
	s.recordResultadoHistoryLocked()

	var out []OutboundPeer
	if len(relayRaw) > 0 {
		forwarded := s.broadcastLocked([][]byte{relayRaw}, from.id)
		if len(forwarded) > 0 {
			s.stats.PacketsRelayed++
			s.logLocked("Relay repassou %s (ttl=%d) para %d vizinho(s)",
				packetTypeName(pkt.Header.Type), relayRaw[2], len(forwarded))
			out = append(out, forwarded...)
		}
	}

	// Se recebemos ANUNCIO_MESA com ballot_hash que ainda não temos, pede sync ao remetente.
	if pkt.Header.Type == bleproto.TypeAnuncioMesa {
		if an, ok := s.relay.Anuncio(); ok && an.ElectionStatus == bleproto.StatusEscrutinioAberto && an.RoundID > 0 {
			ced, hasCed := s.relay.CedulaAtual()
			if !hasCed || ced.RoundID != an.RoundID {
				if syncRaw, err := s.relay.MakeSyncPacket(); err == nil {
					if ob, ok := s.encodeFramesForPeerLocked(from, [][]byte{syncRaw}); ok {
						out = append(out, ob)
					}
				}
			}
		}
	}

	return out
}

func (s *Session) checkPendingVoteReceiptLocked() {
	if s.vote == nil || s.vote.resolved || s.relay == nil {
		return
	}
	st, found := s.relay.LookupRecibo(s.vote.payload.RoundID, s.vote.payload.ReceiptNonce)
	if !found {
		return
	}
	s.vote.resolved = true
	s.vote.statusCode = st
	s.vote.latencyMS = s.now().Sub(s.vote.sentAt).Milliseconds()
	if s.vote.latencyMS < 0 {
		s.vote.latencyMS = 0
	}
	s.logLocked("Recibo confirmado: %s em %d ms (tentativas=%d)",
		receiptStatusLabel(st), s.vote.latencyMS, s.vote.attempts)
}

// CastVote cifra um voto E2EE (VOTO_ENVELOPE de 87 bytes) no modo Delegado e
// devolve os frames para difusão aos vizinhos GATT + a string V1:... de
// fallback óptico via QR Code.
func (s *Session) CastVote(token string, kind uint8, voteeID uint32) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.role != RoleVoter || s.relay == nil {
		return s.errResultLocked("Delegado precisa estar pareado com a Mesa para votar")
	}
	an, ok := s.relay.Anuncio()
	if !ok || an.ElectionStatus != bleproto.StatusEscrutinioAberto || an.RoundID == 0 {
		return s.errResultLocked("nenhum escrutínio aberto recebido da Mesa")
	}

	var nonce [8]byte
	if _, err := io.ReadFull(rand.Reader, nonce[:]); err != nil {
		return s.errResultLocked(fmt.Sprintf("falha no CSPRNG: %v", err))
	}

	vp := bleproto.VotoPayload{
		RoundID:      an.RoundID,
		Token:        strings.ToUpper(strings.TrimSpace(token)),
		Kind:         kind,
		VoteeID:      voteeID,
		ReceiptNonce: nonce,
	}
	pkt, err := bleproto.SealVoteEnvelope(s.relay.ElectionID, s.relay.EncPub, vp)
	if err != nil {
		return s.errResultLocked(fmt.Sprintf("falha ao cifrar voto: %v", err))
	}
	raw, err := pkt.Encode()
	if err != nil {
		return s.errResultLocked(fmt.Sprintf("falha ao serializar voto: %v", err))
	}
	qrVote, err := bleproto.EncodeVoteQR(raw)
	if err != nil {
		return s.errResultLocked(fmt.Sprintf("falha ao gerar QR do voto: %v", err))
	}

	// Registra no buffer local do relay para store-and-forward caso conecte a um
	// novo vizinho antes de receber o recibo.
	s.relay.Dedupe.SeenOrAdd(pkt.Header.PacketID)
	s.relay.VoteBuf.Add(an.RoundID, pkt.Header.PacketID, raw)

	now := s.now()
	s.vote = &pendingVoteState{
		payload:    vp,
		receiptID:  bleproto.ReceiptID(nonce),
		sentAt:     now,
		lastSentAt: now,
		attempts:   1,
		latencyMS:  -1,
		qrVote:     qrVote,
	}

	out := s.broadcastLocked([][]byte{raw}, "")
	s.logLocked("VOTO_ENVELOPE cifrado (%dB, recibo=%x) enviado para %d par(es)",
		len(raw), s.vote.receiptID[:4], len(out))

	res := s.okResultLocked(out)
	res.QRVote = qrVote
	return res
}

// TickRetransmit verifica se há voto pendente sem recibo há >= 4 s e gera um
// novo VOTO_ENVELOPE com chave efêmera X25519 inédita e o MESMO receipt_nonce
// (§5.3 — retransmissão idempotente atravessando DedupeCache).
func (s *Session) TickRetransmit() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.role == RoleBoard {
		if s.webDirty.Swap(false) && s.board != nil {
			return s.syncBoardAndBroadcastLocked("Sincronizado após alteração via Rede Local")
		}
		return s.okResultLocked(nil)
	}
	if s.role != RoleVoter || s.relay == nil {
		return s.okResultLocked(nil)
	}
	solOut := s.retransmitirSolicitacaoLocked()
	if s.vote == nil || s.vote.resolved {
		return s.okResultLocked(solOut)
	}
	if len(s.peers) == 0 || s.vote.attempts >= maxRetransmitTries {
		return s.okResultLocked(solOut)
	}
	now := s.now()
	if now.Sub(s.vote.lastSentAt) < retransmitInterval {
		return s.okResultLocked(solOut)
	}

	pkt, err := bleproto.SealVoteEnvelope(s.relay.ElectionID, s.relay.EncPub, s.vote.payload)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	raw, err := pkt.Encode()
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	s.relay.Dedupe.SeenOrAdd(pkt.Header.PacketID)
	s.relay.VoteBuf.Add(s.vote.payload.RoundID, pkt.Header.PacketID, raw)

	s.vote.attempts++
	s.vote.lastSentAt = now
	out := s.broadcastLocked([][]byte{raw}, "")
	s.logLocked("Retransmissão idempotente #%d do voto (recibo=%x)",
		s.vote.attempts, s.vote.receiptID[:4])
	return s.okResultLocked(append(solOut, out...))
}

// BoardCloseRound encerra o escrutínio aberto na Mesa, confirma a limpeza de
// segredos em RAM (ADR-0013) e difunde ANUNCIO_MESA + RESULTADO pela malha.
func (s *Session) BoardCloseRound() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.role != RoleBoard || s.board == nil || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	ctx := context.Background()
	openRound, _, hasOpen, err := s.st.OpenRound(ctx, s.congID)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	if !hasOpen {
		return s.errResultLocked("nenhum escrutínio aberto para encerrar")
	}
	if _, err := s.st.EncerrarEscrutinio(ctx, openRound.ID); err != nil {
		return s.errResultLocked(err.Error())
	}
	if err := s.board.SyncFromStore(ctx); err != nil {
		return s.errResultLocked(err.Error())
	}

	var bcast [][]byte
	if an := s.board.AnuncioPacket(); len(an) > 0 {
		bcast = append(bcast, an)
	}
	if res := s.board.ResultadoPacket(); len(res) > 0 {
		bcast = append(bcast, res)
	}
	out := s.broadcastLocked(bcast, "")
	s.broadcastWebIfRunning()
	s.logLocked("Escrutínio #%d encerrado · RESULTADO assinado difundido · segredos RAM zerados=%v",
		openRound.Numero, !s.board.HasRoundSecrets())
	return s.okResultLocked(out)
}

// BoardOpenNextRound abre o próximo escrutínio (ou próximo cargo) na Mesa e
// difunde ANUNCIO_MESA + CEDULA pela malha.
func (s *Session) BoardOpenNextRound() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.role != RoleBoard || s.board == nil || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	ctx := context.Background()
	if _, _, hasOpen, err := s.st.OpenRound(ctx, s.congID); err != nil {
		return s.errResultLocked(err.Error())
	} else if hasOpen {
		return s.errResultLocked("já existe um escrutínio aberto")
	}
	if len(s.posIDs) == 0 {
		return s.errResultLocked("nenhum cargo cadastrado")
	}

	// Se o último escrutínio já elegeu alguém, avança para o próximo cargo.
	if latest, ok, err := s.st.LatestRound(ctx, s.congID); err == nil && ok {
		if t, err := s.st.Tally(ctx, latest.ID); err == nil && t.Eleito != nil {
			if s.activePos+1 < len(s.posIDs) {
				s.activePos++
			}
		}
	}
	posID := s.posIDs[s.activePos]
	r, err := s.st.AbrirCargo(ctx, s.congID, posID, nil)
	if err != nil {
		// Tenta o próximo cargo se o atual já encerrou.
		if s.activePos+1 < len(s.posIDs) {
			s.activePos++
			posID = s.posIDs[s.activePos]
			r, err = s.st.AbrirCargo(ctx, s.congID, posID, nil)
		}
		if err != nil {
			return s.errResultLocked(err.Error())
		}
	}
	if err := s.board.SyncFromStore(ctx); err != nil {
		return s.errResultLocked(err.Error())
	}

	var bcast [][]byte
	if an := s.board.AnuncioPacket(); len(an) > 0 {
		bcast = append(bcast, an)
	}
	if ced := s.board.CedulaPacket(); len(ced) > 0 {
		bcast = append(bcast, ced)
	}
	out := s.broadcastLocked(bcast, "")
	s.broadcastWebIfRunning()
	s.logLocked("Novo escrutínio aberto (round=%d, nº %d) · cédula=%dB",
		r.ID, r.Numero, len(s.board.CedulaPacket()))
	return s.okResultLocked(out)
}

// BoardIngestVoteQR ingere um voto vindo do fallback óptico QR Code (V1:...)
// na Mesa e difunde RECIBOS + ANUNCIO_MESA atualizados.
func (s *Session) BoardIngestVoteQR(qr string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.role != RoleBoard || s.board == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	res, err := s.board.IngestVoteQR(context.Background(), qr)
	if err != nil {
		s.stats.Errors++
		return s.errResultLocked(fmt.Sprintf("QR de voto inválido: %v", err))
	}
	s.logLocked("Fallback QR ingerido na Mesa -> %s (novo=%v, recibo=%x)",
		receiptStatusLabel(res.Status), res.NewVote, res.ReceiptID[:4])

	var bcast [][]byte
	if rec := s.board.RecibosPacket(res.RoundID); len(rec) > 0 {
		bcast = append(bcast, rec)
	}
	if an := s.board.AnuncioPacket(); len(an) > 0 {
		bcast = append(bcast, an)
	}
	out := s.broadcastLocked(bcast, "")
	return s.okResultLocked(out)
}

// State devolve o snapshot atual para a UI nativa.
func (s *Session) State() StateSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

// MarshalJSON helper para a ponte C/JNI.
func (r ActionResult) JSON() string {
	b, _ := json.Marshal(r)
	return string(b)
}

func (s StateSnapshot) JSON() string {
	b, _ := json.Marshal(s)
	return string(b)
}

func (s *Session) okResultLocked(send []OutboundPeer) ActionResult {
	return ActionResult{
		OK:    true,
		Send:  send,
		State: s.snapshotLocked(),
	}
}

func (s *Session) errResultLocked(msg string) ActionResult {
	s.stats.Errors++
	s.logLocked("ERRO: %s", msg)
	return ActionResult{
		OK:    false,
		Error: msg,
		State: s.snapshotLocked(),
	}
}

func (s *Session) broadcastLocked(packets [][]byte, excludePeerID string) []OutboundPeer {
	if len(packets) == 0 {
		return nil
	}
	var out []OutboundPeer
	for _, peer := range s.sortedPeersLocked() {
		if peer.id == excludePeerID {
			continue
		}
		if ob, ok := s.encodeFramesForPeerLocked(peer, packets); ok {
			out = append(out, ob)
		}
	}
	return out
}

func (s *Session) encodeFramesForPeerLocked(peer *peerLink, packets [][]byte) (OutboundPeer, bool) {
	if len(packets) == 0 {
		return OutboundPeer{}, false
	}
	var frames []string
	for _, pkt := range packets {
		if len(pkt) == 0 {
			continue
		}
		xferID := peer.nextXferID
		peer.nextXferID++
		if peer.nextXferID == 0 {
			peer.nextXferID = 1
		}
		split, err := bleproto.SplitFrames(xferID, pkt, peer.mtu)
		if err != nil {
			s.stats.Errors++
			s.logLocked("Falha ao fragmentar pacote (%dB, MTU=%d): %v", len(pkt), peer.mtu, err)
			continue
		}
		s.stats.PacketsTX++
		for _, f := range split {
			peer.framesTX++
			s.stats.FramesTX++
			frames = append(frames, base64.StdEncoding.EncodeToString(f))
		}
	}
	if len(frames) == 0 {
		return OutboundPeer{}, false
	}
	return OutboundPeer{PeerID: peer.id, Frames: frames}, true
}

func (s *Session) sortedPeersLocked() []*peerLink {
	out := make([]*peerLink, 0, len(s.peers))
	for _, p := range s.peers {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

func (s *Session) snapshotLocked() StateSnapshot {
	snap := StateSnapshot{
		Role:        s.role,
		ServiceUUID: bleproto.ServiceUUID,
		CharTXUUID:  bleproto.CharTXUUID,
		CharRXUUID:  bleproto.CharRXUUID,
		Peers:       make([]PeerSnapshot, 0, len(s.peers)),
		Stats:       s.stats,
		Logs:        append([]string(nil), s.logs...),
	}
	for _, p := range s.sortedPeersLocked() {
		snap.Peers = append(snap.Peers, PeerSnapshot{
			PeerID:   p.id,
			MTU:      p.mtu,
			FramesRX: p.framesRX,
			FramesTX: p.framesTX,
		})
	}

	switch s.role {
	case RoleBoard:
		if s.board != nil {
			k := s.board.Keys()
			snap.ElectionID = hex.EncodeToString(k.ElectionID[:])
			snap.SAS = bleproto.FormatSAS(k.SAS)
			snap.LocalName = k.LocalName()
			snap.PairingURI = k.PairingURI()
			snap.Paired = true
			snap.SpikeTokens = append([]SpikeTokenInfo(nil), s.spikeTokens...)
			snap.Board = s.buildBoardManagementLocked()
			snap.Lan = s.lanSnapshotLocked()
			snap.Stats.HasRoundSecrets = s.board.HasRoundSecrets()

			if raw := s.board.AnuncioPacket(); len(raw) > 0 {
				if pkt, err := bleproto.DecodePacket(raw); err == nil {
					if an, err := bleproto.UnmarshalAnuncioMesa(pkt.Payload, &k.SignPub); err == nil {
						snap.Anuncio = toAnuncioSnapshot(an)
					}
				}
			}
			if raw := s.board.CedulaPacket(); len(raw) > 0 {
				if pkt, err := bleproto.DecodePacket(raw); err == nil {
					if ced, _, err := bleproto.UnmarshalCedula(pkt.Payload, k.SignPub); err == nil {
						snap.Cedula = toCedulaSnapshot(ced)
					}
				}
			}
			if raw := s.board.ResultadoPacket(); len(raw) > 0 {
				if pkt, err := bleproto.DecodePacket(raw); err == nil {
					if res, err := bleproto.UnmarshalResultado(pkt.Payload, k.SignPub); err == nil {
						snap.Resultado = toResultadoSnapshot(res)
					}
				}
			}
		}

	case RoleVoter:
		if s.relay != nil {
			snap.ElectionID = hex.EncodeToString(s.relay.ElectionID[:])
			snap.SAS = bleproto.FormatSAS(bleproto.ComputeSAS(s.relay.SignPub, s.relay.EncPub))
			snap.LocalName = bleproto.LocalName(s.relay.ElectionID)
			snap.PairingURI = bleproto.EncodePairingURI(s.relay.SignPub, s.relay.EncPub)
			snap.Paired = true

			if an, ok := s.relay.Anuncio(); ok {
				snap.Anuncio = toAnuncioSnapshot(an)
			}
			if ced, ok := s.relay.CedulaAtual(); ok {
				snap.Cedula = toCedulaSnapshot(ced)
			}
			if res, ok := s.relay.ResultadoAtual(); ok {
				snap.Resultado = toResultadoSnapshot(res)
			}
			if len(s.resultadosHist) > 0 {
				snap.ResultadosHistorico = append([]ResultadoSnapshot(nil), s.resultadosHist...)
			}
			if s.tokenCheck != nil {
				snap.TokenValidation = s.tokenCheck.snapshot()
			}
			if rol, ok := s.relay.RolAtual(); ok {
				snap.Rol = make([]VotavelSnapshot, 0, len(rol.Nomes))
				for _, n := range rol.Nomes {
					snap.Rol = append(snap.Rol, VotavelSnapshot{ElectorID: n.ElectorID, Nome: n.Nome, Unidade: n.Unidade})
				}
			}
			if s.sol != nil {
				snap.Solicitacao = s.sol.snapshot()
				if !s.sol.final() {
					snap.Solicitacao.Salva = s.sol.salvar(s.relay.ElectionID)
				}
			}
		} else if s.discovered != nil {
			snap.PendingPairing = &PendingPairing{
				ElectionID:   hex.EncodeToString(s.discovered.electionID[:]),
				SAS:          s.discovered.sas,
				EntidadeNome: s.discovered.entidadeNome,
				PairingURI:   s.discovered.pairingURI,
			}
		}

		if s.vote != nil {
			stCode := -1
			stText := "Aguardando recibo na malha..."
			if s.vote.resolved {
				stCode = int(s.vote.statusCode)
				stText = receiptStatusLabel(s.vote.statusCode)
			}
			snap.VoteTracker = &VoteTrackerSnapshot{
				RoundID:    s.vote.payload.RoundID,
				ReceiptID:  hex.EncodeToString(s.vote.receiptID[:]),
				Pending:    !s.vote.resolved,
				Attempts:   s.vote.attempts,
				StatusCode: stCode,
				StatusText: stText,
				LatencyMS:  s.vote.latencyMS,
				QRVote:     s.vote.qrVote,
			}
		}
	}

	return snap
}

func (s *Session) logLocked(format string, args ...any) {
	line := s.now().Format("15:04:05") + " " + fmt.Sprintf(format, args...)
	if len(s.logs) >= maxLogEntries {
		s.logs = s.logs[1:]
	}
	s.logs = append(s.logs, line)
}

func seedSpikeElection(ctx context.Context, st *store.Store) (int64, []int64, []SpikeTokenInfo, error) {
	congID, err := st.CreateCongress(ctx, store.AmbitoFederacao, "UMP", "Federação de UMPs", 2026)
	if err != nil {
		return 0, nil, nil, err
	}
	loc1, err := st.AddLocal(ctx, congID, "IPB Central", 0)
	if err != nil {
		return 0, nil, nil, err
	}
	loc2, err := st.AddLocal(ctx, congID, "IPB Jardins", 0)
	if err != nil {
		return 0, nil, nil, err
	}
	if err := st.GenerateTokens(ctx, congID, 30); err != nil {
		return 0, nil, nil, err
	}
	if err := st.AddPosition(ctx, congID, "Presidente", store.RolePresidente, 1); err != nil {
		return 0, nil, nil, err
	}
	if err := st.AddPosition(ctx, congID, "Vice-presidente", store.RoleVice, 2); err != nil {
		return 0, nil, nil, err
	}
	if err := st.AddPosition(ctx, congID, "Tesoureiro", store.RoleTesoureiro, 3); err != nil {
		return 0, nil, nil, err
	}

	// 20 delegados credenciados: garante CEDULA ~800–1000B para exercitar
	// fragmentação GATT real em MTU 23 e MTU 185 (issue #21 Incógnita 1).
	nomes := []string{
		"Ana Clara Silva", "Bruno Souza", "Caio Pereira", "Dora Mendes",
		"Elias Costa", "Fernanda Lima", "Gabriel Rocha", "Helena Martins",
		"Igor Almeida", "Julia Ferreira", "Lucas Ribeiro", "Mariana Gomes",
		"Mateus Carvalho", "Natalia Dias", "Otavio Barbosa", "Paula Teixeira",
		"Rafael Moreira", "Sofia Nunes", "Thiago Araujo", "Vitoria Castro",
	}
	tokens := make([]SpikeTokenInfo, 0, 6)
	for i, nome := range nomes {
		loc := loc1
		if i%2 == 1 {
			loc = loc2
		}
		eid, err := st.AddElector(ctx, congID, nome, &loc, nil, false, "1998-05-10")
		if err != nil {
			return 0, nil, nil, err
		}
		tok, err := st.Credenciar(ctx, congID, eid)
		if err != nil {
			return 0, nil, nil, err
		}
		if i < 6 {
			tokens = append(tokens, SpikeTokenInfo{
				ElectorID: uint32(eid),
				Nome:      nome,
				Token:     tok,
			})
		}
	}

	if err := st.DeclararAbertura(ctx, congID); err != nil {
		return 0, nil, nil, err
	}
	positions, err := st.Positions(ctx, congID)
	if err != nil {
		return 0, nil, nil, err
	}
	posIDs := make([]int64, 0, len(positions))
	for _, p := range positions {
		posIDs = append(posIDs, p.ID)
	}
	if len(posIDs) == 0 {
		return 0, nil, nil, errors.New("nenhum cargo criado")
	}
	if _, err := st.AbrirCargo(ctx, congID, posIDs[0], nil); err != nil {
		return 0, nil, nil, err
	}
	return congID, posIDs, tokens, nil
}

func toAnuncioSnapshot(a bleproto.AnuncioMesa) *AnuncioSnapshot {
	return &AnuncioSnapshot{
		StateVer:          a.StateVer,
		ElectionStatus:    a.ElectionStatus,
		StatusLabel:       electionStatusLabel(a.ElectionStatus),
		AberturaDeclarada: a.AberturaDeclarada,
		SolicitacoesAbertas: a.SolicitacoesAbertas,
		ForaDoRolPedeUnidade: a.ForaDoRolPedeUnidade,
		RoundID:           a.RoundID,
		EscrutinioNum:     a.EscrutinioNum,
		VotaramCount:      a.VotaramCount,
		PresentesCount:    a.PresentesCount,
		ReceiptsVer:       a.ReceiptsVer,
		ResultVer:         a.ResultVer,
		EntidadeNome:      a.EntidadeNome,
		CargoNome:         a.CargoNome,
	}
}

func toCedulaSnapshot(c bleproto.Cedula) *CedulaSnapshot {
	out := &CedulaSnapshot{
		RoundID:       c.RoundID,
		CargoNome:     c.CargoNome,
		AtribuicaoRef: c.AtribuicaoRef,
		Restrito:      c.Restrito,
		Votaveis:      make([]VotavelSnapshot, 0, len(c.Votaveis)),
	}
	for _, v := range c.Votaveis {
		out.Votaveis = append(out.Votaveis, VotavelSnapshot{
			ElectorID: v.ElectorID,
			Nome:      v.Nome,
			Unidade:   v.Unidade,
		})
	}
	return out
}

func toResultadoSnapshot(r bleproto.Resultado) *ResultadoSnapshot {
	out := &ResultadoSnapshot{
		RoundID:        r.RoundID,
		ResultVer:      r.ResultVer,
		CargoNome:      r.CargoNome,
		EscrutinioNum:  r.EscrutinioNum,
		Presentes:      r.Presentes,
		Depositados:    r.Depositados,
		Limiar:         r.Limiar,
		Brancos:        r.Brancos,
		Nulos:          r.Nulos,
		Abstencoes:     r.Abstencoes,
		EleitoID:       r.EleitoID,
		DesempateIdade: r.DesempateIdade,
		Linhas:         make([]ResultadoLinhaSnapshot, 0, len(r.Linhas)),
	}
	for _, l := range r.Linhas {
		out.Linhas = append(out.Linhas, ResultadoLinhaSnapshot{
			ElectorID: l.ElectorID,
			Nome:      l.Nome,
			Unidade:   l.Unidade,
			Votos:     l.Votos,
		})
	}
	return out
}

func clampMTU(mtu int) int {
	if mtu < bleproto.MinMTU {
		return bleproto.MinMTU
	}
	if mtu > bleproto.MaxMTU {
		return bleproto.MaxMTU
	}
	return mtu
}

func shortPeerID(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[:8]
}

func electionStatusLabel(code uint8) string {
	switch code {
	case bleproto.StatusAguardando:
		return "Aguardando abertura"
	case bleproto.StatusEscrutinioAberto:
		return "Escrutínio aberto"
	case bleproto.StatusEscrutinioEncerrado:
		return "Escrutínio encerrado"
	case bleproto.StatusEleicaoEncerrada:
		return "Eleição encerrada"
	default:
		return fmt.Sprintf("Desconhecido (%d)", code)
	}
}

func receiptStatusLabel(code uint8) string {
	switch code {
	case bleproto.ReceiptAceito:
		return "ACEITO"
	case bleproto.ReceiptTokenInvalido:
		return "TOKEN_INVALIDO"
	case bleproto.ReceiptJaVotou:
		return "JA_VOTOU"
	case bleproto.ReceiptEscrutinioFechado:
		return "ESCRUTINIO_FECHADO"
	case bleproto.ReceiptVotadoInvalido:
		return "VOTADO_INVALIDO"
	default:
		return fmt.Sprintf("STATUS_%d", code)
	}
}

func packetTypeName(t uint8) string {
	switch t {
	case bleproto.TypeAnuncioMesa:
		return "ANUNCIO_MESA"
	case bleproto.TypeCedula:
		return "CEDULA"
	case bleproto.TypeVotoEnvelope:
		return "VOTO_ENVELOPE"
	case bleproto.TypeRecibos:
		return "RECIBOS"
	case bleproto.TypeResultado:
		return "RESULTADO"
	case bleproto.TypePedidoSync:
		return "PEDIDO_SYNC"
	case bleproto.TypeValidarToken:
		return "VALIDAR_TOKEN"
	case bleproto.TypeSolicitacaoAcesso:
		return "SOLICITACAO_ACESSO"
	case bleproto.TypeRespostaSolicitacao:
		return "RESPOSTA_SOLICITACAO"
	case bleproto.TypeRol:
		return "ROL"
	default:
		return fmt.Sprintf("TIPO_0x%02x", t)
	}
}
