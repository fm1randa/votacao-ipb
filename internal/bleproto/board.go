package bleproto

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"sync"

	"votacao-ipb/internal/store"
)

// IngestResult descreve o desfecho da ingestão de um pacote na Mesa.
type IngestResult struct {
	Type      uint8 // TypeVotoEnvelope | TypeValidarToken
	RoundID   uint32
	ReceiptID [8]byte
	Status    uint8 // ReceiptAceito, ReceiptJaVotou, ...
	NewVote   bool  // true somente quando um voto novo foi persistido no SQLite

	// Solicitação de acesso (TypeSolicitacaoAcesso): a RESPOSTA_SOLICITACAO
	// assinada a difundir e se uma Solicitação nova entrou na fila do store.
	Resposta        []byte
	NovaSolicitacao bool
}

// BoardEngine é a máquina de estados BLE da Mesa integrada ao *store.Store
// único (ADR-0016). Coexiste com o servidor Web/LAN: votos gravados aqui vão
// para o mesmo SQLite WAL e disparam onBroadcast (ex.: web.Hub.Broadcast).
//
// Sigilo (ADR-0013): os mapas de idempotência de recibos (ramSalt, ramReceipts,
// roundReceipts) vivem exclusivamente em RAM durante o escrutínio aberto e são
// explicitamente zerados ao encerrar o escrutínio.
type BoardEngine struct {
	storeFn     func() *store.Store
	keys        *BoardKeys
	onBroadcast func()

	mu sync.Mutex

	stateVer    uint32
	receiptsVer uint32
	resultVer   uint32

	anuncio      AnuncioMesa
	anuncioRaw   []byte
	cedula       Cedula
	cedulaHash   [32]byte
	cedulaRaw    []byte
	hasCedula    bool
	resultado    Resultado
	resultadoRaw []byte
	hasResultado bool
	lastResultID uint32

	// Segredos voláteis exclusivos do escrutínio aberto (zerados ao encerrar).
	openRoundID   uint32
	ramSalt       [32]byte
	ramSaltSet    bool
	ramReceipts   map[[32]byte][8]byte // HMAC(ramSalt, token) -> receipt_id aceito
	roundReceipts map[[8]byte]uint8    // receipt_id -> status (escrutínio aberto)
	roundOrder    [][8]byte            // ordem determinística de emissão
	roundRecRaw   []byte

	// Recibos de validação antecipada de token (round_id = 0).
	tokenReceipts map[[8]byte]uint8
	tokenOrder    [][8]byte
	tokenRecVer   uint32
	tokenRecRaw   []byte

	// Rol difundido para a Solicitação de acesso (nomes não credenciados).
	rolVer  uint32
	rolHash [32]byte
	rolRaw  []byte

	// Pedidos recebidos pelo BLE, por pedido_id: cache da última resposta
	// emitida. O vínculo pedido ↔ Solicitação (e o Token já selado) vive no
	// store (solicitacao_ble), então um reinício do app não perde ninguém.
	pedidos map[[8]byte]*pedidoBLE
	respSeq uint32

	// Contadores (state_ver, rol_ver, seq) começam numa "época" persistida que
	// cresce a cada abertura do motor: depois de um reinício do app os relays
	// seguem aceitando as difusões (só aceitam versão maior).
	epocaCarregada bool
}

// bitsPorEpoca: cada abertura do motor tem 2^20 emissões de folga por contador
// antes de alcançar a época seguinte (uma eleição real usa centenas).
const bitsPorEpoca = 20

type pedidoBLE struct {
	status      uint8
	tokenSelado []byte
	raw         []byte
}

// NewBoardEngine cria a máquina de estados da Mesa para um getter dinâmico de
// *store.Store (compatível com troca a quente de Eleição — ADR-0012).
func NewBoardEngine(storeFn func() *store.Store, keys *BoardKeys, onBroadcast func()) (*BoardEngine, error) {
	if storeFn == nil || keys == nil {
		return nil, errors.New("storeFn e keys são obrigatórios")
	}
	return &BoardEngine{
		storeFn:       storeFn,
		keys:          keys,
		onBroadcast:   onBroadcast,
		ramReceipts:   make(map[[32]byte][8]byte),
		roundReceipts: make(map[[8]byte]uint8),
		tokenReceipts: make(map[[8]byte]uint8),
		pedidos:       make(map[[8]byte]*pedidoBLE),
	}, nil
}

// NewBoardEngineForStore é um atalho para um *store.Store fixo.
func NewBoardEngineForStore(st *store.Store, keys *BoardKeys, onBroadcast func()) (*BoardEngine, error) {
	if st == nil {
		return nil, errors.New("store é obrigatório")
	}
	return NewBoardEngine(func() *store.Store { return st }, keys, onBroadcast)
}

// Keys devolve as chaves efêmeras desta sessão BLE da Mesa.
func (b *BoardEngine) Keys() *BoardKeys { return b.keys }

// SyncFromStore sincroniza o snapshot assinado da Mesa (ANUNCIO_MESA, CEDULA e,
// somente após encerramento, RESULTADO) a partir do SQLite. Sempre incrementa
// state_ver (nunca recua, inclusive após Desfazer/Restaurar — ADR-0006).
// Quando detecta que um escrutínio encerrou, zera os segredos em RAM (ADR-0013).
func (b *BoardEngine) SyncFromStore(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.syncFromStoreLocked(ctx)
}

func (b *BoardEngine) syncFromStoreLocked(ctx context.Context) error {
	st := b.storeFn()
	if st == nil {
		return errors.New("nenhuma eleição ativa")
	}
	cong, err := st.FirstCongress(ctx)
	if err != nil {
		return err
	}
	quorum, err := st.Quorum(ctx, cong.ID)
	if err != nil {
		return err
	}

	abertas, err := st.SolicitacoesAbertas(ctx)
	if err != nil {
		return err
	}
	if !b.epocaCarregada {
		epoca, err := st.ProximaVersaoBLE(ctx, "epoca")
		if err != nil {
			return err
		}
		base := epoca << bitsPorEpoca
		b.stateVer, b.rolVer, b.respSeq = max(b.stateVer, base), max(b.rolVer, base), max(b.respSeq, base)
		b.epocaCarregada = true
	}

	openRound, openPos, hasOpen, err := st.OpenRound(ctx, cong.ID)
	if err != nil {
		return err
	}

	b.stateVer++
	anuncio := AnuncioMesa{
		StateVer:             b.stateVer,
		AberturaDeclarada:    cong.AberturaDeclarada,
		PresentesCount:       clampU16(quorum.Presentes),
		EntidadeNome:         cong.Nome,
		SolicitacoesAbertas:  !cong.Encerrada && abertas,
		ForaDoRolPedeUnidade: cong.Ambito != store.AmbitoLocal,
		SignPub:              b.keys.SignPub,
		EncPub:               b.keys.EncPub,
	}

	if hasOpen && !cong.Encerrada {
		rid := uint32(openRound.ID)
		if b.openRoundID != rid {
			b.clearRoundSecretsLocked()
			if _, err := io.ReadFull(rand.Reader, b.ramSalt[:]); err != nil {
				return err
			}
			b.ramSaltSet = true
			b.openRoundID = rid
			b.receiptsVer++
		}

		// Monta a cédula atual do escrutínio aberto.
		posFull, err := st.GetPosition(ctx, openPos.ID)
		if err != nil {
			return err
		}
		atribRef := ""
		if at, ok := store.AtribuicoesCargo(cong.Ambito, cong.Sociedade, posFull.Role); ok {
			atribRef = at.Ref
		}
		indCount, err := st.IndicadosCount(ctx, openRound.ID)
		if err != nil {
			return err
		}
		votaveis, err := st.VotableElectors(ctx, openRound.ID)
		if err != nil {
			return err
		}
		ced := Cedula{
			RoundID:       rid,
			CargoNome:     posFull.Nome,
			AtribuicaoRef: atribRef,
			Restrito:      indCount > 0 || openRound.Runoff,
			Votaveis:      make([]VotavelBLE, 0, len(votaveis)),
		}
		for _, e := range votaveis {
			ced.Votaveis = append(ced.Votaveis, VotavelBLE{
				ElectorID: uint32(e.ID),
				Nome:      e.Nome,
				Unidade:   unidadeDe(e),
			})
		}
		hash, err := ced.CanonicalHash()
		if err != nil {
			return err
		}
		cedPkt, err := ced.MarshalSigned(b.keys)
		if err != nil {
			return err
		}
		cedRaw, err := cedPkt.Encode()
		if err != nil {
			return err
		}
		b.cedula = ced
		b.cedulaHash = hash
		b.cedulaRaw = cedRaw
		b.hasCedula = true

		// Apenas progresso (total depositado) — NUNCA placar parcial (ADR-0001).
		tally, err := st.Tally(ctx, openRound.ID)
		if err != nil {
			return err
		}

		anuncio.ElectionStatus = StatusEscrutinioAberto
		anuncio.RoundID = rid
		anuncio.EscrutinioNum = uint8(openRound.Numero)
		anuncio.VotaramCount = clampU16(tally.Depositados)
		anuncio.BallotHash = hash
		anuncio.ReceiptsVer = b.receiptsVer
		anuncio.ResultVer = b.resultVer
		anuncio.CargoNome = posFull.Nome

		if err := b.rebuildRoundReceiptsLocked(); err != nil {
			return err
		}
	} else {
		// Nenhum escrutínio aberto: zera imediatamente segredos em RAM (ADR-0013).
		b.clearRoundSecretsLocked()
		b.hasCedula = false
		b.cedula = Cedula{}
		b.cedulaHash = [32]byte{}
		b.cedulaRaw = nil

		latest, hasLatest, err := st.LatestRound(ctx, cong.ID)
		if err != nil {
			return err
		}
		if hasLatest && latest.Status == "encerrado" {
			tally, err := st.Tally(ctx, latest.ID)
			if err != nil {
				return err
			}
			b.resultVer++
			res := buildResultado(tally, b.resultVer)
			resPkt, err := res.MarshalSigned(b.keys)
			if err != nil {
				return err
			}
			resRaw, err := resPkt.Encode()
			if err != nil {
				return err
			}
			b.resultado = res
			b.resultadoRaw = resRaw
			b.hasResultado = true
			b.lastResultID = uint32(latest.ID)

			anuncio.RoundID = uint32(latest.ID)
			anuncio.EscrutinioNum = uint8(latest.Numero)
			anuncio.VotaramCount = clampU16(tally.Depositados)
			anuncio.CargoNome = tally.PositionNome
			anuncio.ResultVer = b.resultVer
			if cong.Encerrada {
				anuncio.ElectionStatus = StatusEleicaoEncerrada
			} else {
				anuncio.ElectionStatus = StatusEscrutinioEncerrado
			}
		} else {
			if cong.Encerrada {
				anuncio.ElectionStatus = StatusEleicaoEncerrada
			} else {
				anuncio.ElectionStatus = StatusAguardando
			}
			anuncio.ResultVer = b.resultVer
		}
		if cong.Encerrada {
			b.clearTokenReceiptsLocked()
		}
	}

	if err := b.rebuildRolLocked(ctx, st, cong.ID); err != nil {
		return err
	}

	anPkt, err := anuncio.MarshalSigned(b.keys)
	if err != nil {
		return err
	}
	anRaw, err := anPkt.Encode()
	if err != nil {
		return err
	}
	b.anuncio = anuncio
	b.anuncioRaw = anRaw
	return nil
}

// ClearRoundSecrets zera explicitamente os segredos em RAM do escrutínio aberto
// (ramSalt, ramReceipts, roundReceipts). Também é chamado automaticamente por
// SyncFromStore ao detectar o encerramento do escrutínio.
func (b *BoardEngine) ClearRoundSecrets() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clearRoundSecretsLocked()
}

func (b *BoardEngine) clearRoundSecretsLocked() {
	for i := range b.ramSalt {
		b.ramSalt[i] = 0
	}
	b.ramSaltSet = false
	b.openRoundID = 0
	clear(b.ramReceipts)
	b.ramReceipts = make(map[[32]byte][8]byte)
	clear(b.roundReceipts)
	b.roundReceipts = make(map[[8]byte]uint8)
	b.roundOrder = nil
	b.roundRecRaw = nil
}

func (b *BoardEngine) clearTokenReceiptsLocked() {
	clear(b.tokenReceipts)
	b.tokenReceipts = make(map[[8]byte]uint8)
	b.tokenOrder = nil
	b.tokenRecRaw = nil
}

// HasRoundSecrets informa se há segredos de escrutínio aberto em RAM (útil
// para testes de sigilo pós-encerramento).
func (b *BoardEngine) HasRoundSecrets() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ramSaltSet || len(b.ramReceipts) > 0 || len(b.roundReceipts) > 0 || len(b.roundOrder) > 0 {
		return true
	}
	for _, x := range b.ramSalt {
		if x != 0 {
			return true
		}
	}
	return false
}

// IngestVoteQR processa um voto entregue pelo fallback óptico via QR Code (§4.3).
func (b *BoardEngine) IngestVoteQR(ctx context.Context, qr string) (IngestResult, error) {
	raw, err := DecodeVoteQR(qr)
	if err != nil {
		return IngestResult{}, err
	}
	return b.IngestPacket(ctx, raw)
}

// IngestPacket processa um pacote destinado à Mesa (VOTO_ENVELOPE ou
// VALIDAR_TOKEN), persistindo votos no *store.Store e atualizando recibos +
// anúncio assinado. Se um voto novo for gravado, chama onBroadcast() fora do lock.
func (b *BoardEngine) IngestPacket(ctx context.Context, raw []byte) (IngestResult, error) {
	pkt, err := DecodePacket(raw)
	if err != nil {
		return IngestResult{}, err
	}
	if pkt.Header.ElectionID != b.keys.ElectionID {
		return IngestResult{}, ErrEleicaoDiferente
	}

	var res IngestResult
	var shouldBroadcast bool

	b.mu.Lock()
	switch pkt.Header.Type {
	case TypeVotoEnvelope:
		res, shouldBroadcast, err = b.ingestVoteLocked(ctx, pkt)
	case TypeValidarToken:
		res, err = b.ingestValidarTokenLocked(ctx, pkt)
	case TypeSolicitacaoAcesso:
		res, err = b.ingestSolicitacaoLocked(ctx, pkt)
	default:
		err = ErrPacoteInvalido
	}
	b.mu.Unlock()

	if err != nil {
		return IngestResult{}, err
	}
	if shouldBroadcast && b.onBroadcast != nil {
		b.onBroadcast()
	}
	return res, nil
}

func (b *BoardEngine) ingestVoteLocked(ctx context.Context, pkt Packet) (IngestResult, bool, error) {
	vote, err := OpenVoteEnvelope(b.keys, pkt)
	if err != nil {
		return IngestResult{}, false, err
	}
	rid := ReceiptID(vote.ReceiptNonce)
	res := IngestResult{
		Type:      TypeVotoEnvelope,
		RoundID:   vote.RoundID,
		ReceiptID: rid,
	}

	// Se não há escrutínio aberto ou é outro escrutínio, rejeita sem mexer no banco.
	if b.openRoundID == 0 || !b.ramSaltSet || vote.RoundID != b.openRoundID {
		res.Status = ReceiptEscrutinioFechado
		return res, false, nil
	}

	ramKey := hmacRAMKey(b.ramSalt, vote.Token)
	if prevRID, exists := b.ramReceipts[ramKey]; exists {
		if prevRID == rid {
			// Retransmissão idempotente do mesmo voto: garante recibo ACEITO sem
			// tocar no SQLite nem duplicar contagem.
			res.Status = ReceiptAceito
			b.recordRoundReceiptLocked(rid, ReceiptAceito)
			if err := b.rebuildRoundReceiptsLocked(); err != nil {
				return IngestResult{}, false, err
			}
			return res, false, nil
		}
		// Mesmo token com outro receipt_nonce → tentativa de voto duplo.
		res.Status = ReceiptJaVotou
		b.recordRoundReceiptLocked(rid, ReceiptJaVotou)
		b.receiptsVer++
		if err := b.refreshAnuncioProgressLocked(); err != nil {
			return IngestResult{}, false, err
		}
		return res, false, nil
	}

	kindStr, err := vote.KindString()
	if err != nil {
		return IngestResult{}, false, err
	}
	st := b.storeFn()
	if st == nil {
		return IngestResult{}, false, errors.New("nenhuma eleição ativa")
	}
	castErr := st.CastVote(ctx, int64(vote.RoundID), vote.Token, kindStr, int64(vote.VoteeID))
	switch {
	case castErr == nil:
		b.ramReceipts[ramKey] = rid
		res.Status = ReceiptAceito
		res.NewVote = true
		b.recordRoundReceiptLocked(rid, ReceiptAceito)
		b.receiptsVer++
		b.anuncio.VotaramCount++
		if err := b.refreshAnuncioProgressLocked(); err != nil {
			return IngestResult{}, false, err
		}
		return res, true, nil

	case errors.Is(castErr, store.ErrAlreadyVoted):
		// Ex.: token já votou pelo Web/LAN ou antes de reinício da Mesa.
		res.Status = ReceiptJaVotou
	case errors.Is(castErr, store.ErrInvalidToken):
		res.Status = ReceiptTokenInvalido
	case errors.Is(castErr, store.ErrRoundClosed):
		res.Status = ReceiptEscrutinioFechado
	case errors.Is(castErr, store.ErrInvalidVotee):
		res.Status = ReceiptVotadoInvalido
	default:
		return IngestResult{}, false, castErr
	}

	b.recordRoundReceiptLocked(rid, res.Status)
	b.receiptsVer++
	if err := b.refreshAnuncioProgressLocked(); err != nil {
		return IngestResult{}, false, err
	}
	return res, false, nil
}

func (b *BoardEngine) ingestValidarTokenLocked(ctx context.Context, pkt Packet) (IngestResult, error) {
	req, err := OpenValidarToken(b.keys, pkt)
	if err != nil {
		return IngestResult{}, err
	}
	st := b.storeFn()
	if st == nil {
		return IngestResult{}, errors.New("nenhuma eleição ativa")
	}
	issued, err := st.TokenIssued(ctx, req.Token)
	if err != nil {
		return IngestResult{}, err
	}
	rid := ReceiptID(req.ReceiptNonce)
	status := ReceiptTokenInvalido
	if issued {
		status = ReceiptAceito
	}
	if _, exists := b.tokenReceipts[rid]; !exists {
		b.tokenOrder = append(b.tokenOrder, rid)
	}
	b.tokenReceipts[rid] = status
	b.tokenRecVer++
	if err := b.rebuildTokenReceiptsLocked(); err != nil {
		return IngestResult{}, err
	}
	return IngestResult{
		Type:      TypeValidarToken,
		RoundID:   0,
		ReceiptID: rid,
		Status:    status,
	}, nil
}

func (b *BoardEngine) recordRoundReceiptLocked(rid [8]byte, status uint8) {
	if _, exists := b.roundReceipts[rid]; !exists {
		b.roundOrder = append(b.roundOrder, rid)
	}
	b.roundReceipts[rid] = status
}

func (b *BoardEngine) refreshAnuncioProgressLocked() error {
	if err := b.rebuildRoundReceiptsLocked(); err != nil {
		return err
	}
	b.stateVer++
	b.anuncio.StateVer = b.stateVer
	b.anuncio.ReceiptsVer = b.receiptsVer
	anPkt, err := b.anuncio.MarshalSigned(b.keys)
	if err != nil {
		return err
	}
	anRaw, err := anPkt.Encode()
	if err != nil {
		return err
	}
	b.anuncioRaw = anRaw
	return nil
}

func (b *BoardEngine) rebuildRoundReceiptsLocked() error {
	entries := make([]ReciboEntry, 0, len(b.roundOrder))
	for _, id := range b.roundOrder {
		entries = append(entries, ReciboEntry{ReceiptID: id, Status: b.roundReceipts[id]})
	}
	rec := Recibos{
		RoundID:     b.openRoundID,
		ReceiptsVer: b.receiptsVer,
		Entries:     entries,
	}
	pkt, err := rec.MarshalSigned(b.keys)
	if err != nil {
		return err
	}
	raw, err := pkt.Encode()
	if err != nil {
		return err
	}
	b.roundRecRaw = raw
	return nil
}

func (b *BoardEngine) rebuildTokenReceiptsLocked() error {
	entries := make([]ReciboEntry, 0, len(b.tokenOrder))
	for _, id := range b.tokenOrder {
		entries = append(entries, ReciboEntry{ReceiptID: id, Status: b.tokenReceipts[id]})
	}
	rec := Recibos{
		RoundID:     0,
		ReceiptsVer: b.tokenRecVer,
		Entries:     entries,
	}
	pkt, err := rec.MarshalSigned(b.keys)
	if err != nil {
		return err
	}
	raw, err := pkt.Encode()
	if err != nil {
		return err
	}
	b.tokenRecRaw = raw
	return nil
}

// AnuncioPacket devolve os bytes do ANUNCIO_MESA assinado atual.
func (b *BoardEngine) AnuncioPacket() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.anuncioRaw...)
}

// CedulaPacket devolve os bytes da CEDULA assinada atual (ou nil se nenhum
// escrutínio estiver aberto).
func (b *BoardEngine) CedulaPacket() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hasCedula {
		return nil
	}
	return append([]byte(nil), b.cedulaRaw...)
}

// RecibosPacket devolve os bytes do lote RECIBOS assinado do escrutínio aberto
// (ou dos recibos de validação de token se roundID == 0).
func (b *BoardEngine) RecibosPacket(roundID uint32) []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if roundID == 0 {
		return append([]byte(nil), b.tokenRecRaw...)
	}
	if roundID != b.openRoundID {
		return nil
	}
	return append([]byte(nil), b.roundRecRaw...)
}

// ResultadoPacket devolve os bytes do RESULTADO assinado do último escrutínio
// encerrado (nunca disponível para escrutínio ainda aberto — ADR-0001).
func (b *BoardEngine) ResultadoPacket() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.hasResultado {
		return nil
	}
	return append([]byte(nil), b.resultadoRaw...)
}

// HandleSync devolve os pacotes que faltam a um vizinho com base no PEDIDO_SYNC.
func (b *BoardEngine) HandleSync(peer PedidoSync) [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out [][]byte
	if len(b.anuncioRaw) > 0 && b.anuncio.StateVer > peer.StateVer {
		out = append(out, append([]byte(nil), b.anuncioRaw...))
	}
	if b.hasCedula {
		var prefix [4]byte
		copy(prefix[:], b.cedulaHash[:4])
		if prefix != peer.BallotHashPrefix {
			out = append(out, append([]byte(nil), b.cedulaRaw...))
		}
	}
	if b.openRoundID > 0 && len(b.roundRecRaw) > 0 && b.receiptsVer > peer.ReceiptsVer {
		out = append(out, append([]byte(nil), b.roundRecRaw...))
	}
	if len(b.tokenRecRaw) > 0 {
		out = append(out, append([]byte(nil), b.tokenRecRaw...))
	}
	if len(b.rolRaw) > 0 {
		out = append(out, append([]byte(nil), b.rolRaw...))
	}
	if b.hasResultado && b.resultado.ResultVer > peer.ResultVer {
		out = append(out, append([]byte(nil), b.resultadoRaw...))
	}
	return out
}

func hmacRAMKey(salt [32]byte, token string) [32]byte {
	mac := hmac.New(sha256.New, salt[:])
	mac.Write([]byte(token))
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

func buildResultado(t store.Result, resultVer uint32) Resultado {
	var eleitoID uint32
	if t.Eleito != nil {
		eleitoID = uint32(t.Eleito.ElectorID)
	}
	desempateIdade := false
	if t.Round.Runoff && t.Eleito != nil && len(t.Lines) >= 2 && t.Lines[0].Votos == t.Lines[1].Votos {
		desempateIdade = true
	}
	linhas := make([]ResultadoLinha, 0, len(t.Lines))
	for _, l := range t.Lines {
		linhas = append(linhas, ResultadoLinha{
			ElectorID: uint32(l.ElectorID),
			Nome:      l.Nome,
			Unidade:   l.LocalNome,
			Votos:     clampU16(l.Votos),
		})
	}
	abst := t.Abstencoes
	if abst < 0 {
		abst = 0
	}
	return Resultado{
		RoundID:        uint32(t.Round.ID),
		ResultVer:      resultVer,
		CargoNome:      t.PositionNome,
		EscrutinioNum:  uint8(t.Round.Numero),
		Presentes:      clampU16(t.Presentes),
		Depositados:    clampU16(t.Depositados),
		Limiar:         clampU16(t.Maioria),
		Brancos:        clampU16(t.Brancos),
		Nulos:          clampU16(t.Nulos),
		Abstencoes:     clampU16(abst),
		EleitoID:       eleitoID,
		DesempateIdade: desempateIdade,
		Linhas:         linhas,
	}
}

func clampU16(v int) uint16 {
	if v < 0 {
		return 0
	}
	if v > 0xFFFF {
		return 0xFFFF
	}
	return uint16(v)
}
