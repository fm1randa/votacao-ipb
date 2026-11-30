package bleproto

import (
	"container/list"
	"crypto/rand"
	"io"
	"time"
)

// Constantes da camada de malha (§5).
const (
	DefaultDedupeSize  = 1024
	DefaultDedupeTTL   = 10 * time.Minute
	DefaultVoteBufSize = 64
)

// ---------------------------------------------------------------------------
// DedupeCache (LRU limitado + TTL)
// ---------------------------------------------------------------------------

type dedupeEntry struct {
	id   [6]byte
	seen time.Time
}

// DedupeCache impede tempestades de retransmissão na malha (§5.1).
type DedupeCache struct {
	maxEntries int
	ttl        time.Duration
	now        func() time.Time
	ll         *list.List
	items      map[[6]byte]*list.Element
}

// NewDedupeCache cria um cache LRU com 1024 entradas e TTL de 10 minutos.
func NewDedupeCache(maxEntries int, ttl time.Duration) *DedupeCache {
	if maxEntries <= 0 {
		maxEntries = DefaultDedupeSize
	}
	if ttl <= 0 {
		ttl = DefaultDedupeTTL
	}
	return &DedupeCache{
		maxEntries: maxEntries,
		ttl:        ttl,
		now:        time.Now,
		ll:         list.New(),
		items:      make(map[[6]byte]*list.Element, maxEntries),
	}
}

// SeenOrAdd devolve true se id já foi visto dentro do TTL; caso contrário
// registra o id e devolve false.
func (c *DedupeCache) SeenOrAdd(id [6]byte) bool {
	now := c.now()
	if el, ok := c.items[id]; ok {
		ent := el.Value.(*dedupeEntry)
		if now.Sub(ent.seen) <= c.ttl {
			c.ll.MoveToFront(el)
			return true
		}
		// Expirado: renova timestamp e trata como inédito.
		ent.seen = now
		c.ll.MoveToFront(el)
		return false
	}
	el := c.ll.PushFront(&dedupeEntry{id: id, seen: now})
	c.items[id] = el
	for c.ll.Len() > c.maxEntries {
		oldest := c.ll.Back()
		if oldest == nil {
			break
		}
		ent := oldest.Value.(*dedupeEntry)
		delete(c.items, ent.id)
		c.ll.Remove(oldest)
	}
	return false
}

// Len devolve o total de entradas no cache.
func (c *DedupeCache) Len() int { return c.ll.Len() }

// ---------------------------------------------------------------------------
// VoteRelayBuffer (store-and-forward em RAM para o escrutínio aberto)
// ---------------------------------------------------------------------------

type bufferedVote struct {
	id  [6]byte
	raw []byte
}

// VoteRelayBuffer guarda em RAM até 64 VOTO_ENVELOPE do escrutínio aberto para
// entregar a novos vizinhos via PEDIDO_SYNC (§5.4). É limpo ao encerrar o
// escrutínio ou trocar de rodada.
type VoteRelayBuffer struct {
	maxSize int
	roundID uint32
	votes   []bufferedVote
	seen    map[[6]byte]struct{}
}

// NewVoteRelayBuffer cria o buffer temporário de store-and-forward.
func NewVoteRelayBuffer(maxSize int) *VoteRelayBuffer {
	if maxSize <= 0 {
		maxSize = DefaultVoteBufSize
	}
	return &VoteRelayBuffer{
		maxSize: maxSize,
		seen:    make(map[[6]byte]struct{}, maxSize),
	}
}

// SetActiveRound atualiza o escrutínio aberto; se mudar (ou virar 0), limpa
// imediatamente os envelopes antigos da RAM.
func (b *VoteRelayBuffer) SetActiveRound(roundID uint32) {
	if b.roundID == roundID {
		return
	}
	b.roundID = roundID
	b.Clear()
}

// Clear descarta todos os envelopes do buffer.
func (b *VoteRelayBuffer) Clear() {
	b.votes = nil
	clear(b.seen)
}

// Add inclui um VOTO_ENVELOPE se pertencer ao escrutínio aberto e ainda não
// estiver no buffer.
func (b *VoteRelayBuffer) Add(roundID uint32, id [6]byte, raw []byte) {
	if b.roundID == 0 || roundID != b.roundID {
		return
	}
	if _, ok := b.seen[id]; ok {
		return
	}
	if len(b.votes) >= b.maxSize {
		old := b.votes[0]
		delete(b.seen, old.id)
		b.votes = b.votes[1:]
	}
	cp := append([]byte(nil), raw...)
	b.votes = append(b.votes, bufferedVote{id: id, raw: cp})
	b.seen[id] = struct{}{}
}

// Packets devolve cópia dos envelopes armazenados.
func (b *VoteRelayBuffer) Packets() [][]byte {
	out := make([][]byte, len(b.votes))
	for i, v := range b.votes {
		out[i] = append([]byte(nil), v.raw...)
	}
	return out
}

// Len devolve quantos envelopes estão no buffer.
func (b *VoteRelayBuffer) Len() int { return len(b.votes) }

// ---------------------------------------------------------------------------
// RelayNode — motor de nó votante/relay (usável em testes multi-hop e clientes)
// ---------------------------------------------------------------------------

// RelayNode implementa o comportamento de um celular delegado na malha BLE:
// valida assinaturas da Mesa antes de propagar, mantém cache do estado atual e
// repassa votos cifrados sem jamais possuir a chave privada da Mesa.
type RelayNode struct {
	NodeID     [8]byte
	ElectionID [4]byte
	SignPub    [32]byte
	EncPub     [32]byte

	Dedupe  *DedupeCache
	VoteBuf *VoteRelayBuffer

	hasAnuncio bool
	anuncio    AnuncioMesa
	anuncioRaw []byte
	hasCedula  bool
	cedula     Cedula
	cedulaHash [32]byte
	cedulaRaw  []byte
	recibos    map[uint32]Recibos
	recibosRaw map[uint32][]byte
	hasResult  bool
	resultado  Resultado
	resultRaw  []byte

	// Solicitação de acesso: rol difundido e respostas da Mesa (por pedido_id).
	hasRol    bool
	rol       Rol
	rolRaw    []byte
	respostas map[[8]byte]RespostaSolicitacao
}

// maxRespostasGuardadas limita a memória de respostas de terceiros num relay.
const maxRespostasGuardadas = 256

// NewRelayNode cria um nó pareado com as chaves públicas da Mesa.
func NewRelayNode(signPub, encPub [32]byte) (*RelayNode, error) {
	var nodeID [8]byte
	if _, err := io.ReadFull(rand.Reader, nodeID[:]); err != nil {
		return nil, err
	}
	return &RelayNode{
		NodeID:     nodeID,
		ElectionID: ComputeElectionID(signPub, encPub),
		SignPub:    signPub,
		EncPub:     encPub,
		Dedupe:     NewDedupeCache(DefaultDedupeSize, DefaultDedupeTTL),
		VoteBuf:    NewVoteRelayBuffer(DefaultVoteBufSize),
		recibos:    make(map[uint32]Recibos),
		recibosRaw: make(map[uint32][]byte),
		respostas:  make(map[[8]byte]RespostaSolicitacao),
	}, nil
}

// HandleIncoming processa um pacote recebido de um vizinho. Se o pacote for
// válido, inédito e tiver TTL > 1, devolve os bytes prontos para retransmissão
// (com TTL decrementado) aos demais vizinhos; caso contrário, relayRaw == nil.
func (n *RelayNode) HandleIncoming(raw []byte) (relayRaw []byte, err error) {
	pkt, err := DecodePacket(raw)
	if err != nil {
		return nil, err
	}
	if pkt.Header.ElectionID != n.ElectionID {
		return nil, ErrEleicaoDiferente
	}
	if pkt.Header.Type == TypePedidoSync {
		return nil, nil // PEDIDO_SYNC nunca é retransmitido (ttl=1)
	}
	if n.Dedupe.SeenOrAdd(pkt.Header.PacketID) {
		return nil, nil
	}

	// Valida autenticidade/formato ANTES de aceitar ou propagar (§5.2).
	switch pkt.Header.Type {
	case TypeAnuncioMesa:
		a, err := UnmarshalAnuncioMesa(pkt.Payload, &n.SignPub)
		if err != nil {
			return nil, err
		}
		if a.EncPub != n.EncPub {
			return nil, ErrChavesDivergentes
		}
		if !n.hasAnuncio || a.StateVer > n.anuncio.StateVer {
			n.hasAnuncio = true
			n.anuncio = a
			n.anuncioRaw = append([]byte(nil), raw...)
			if a.ElectionStatus == StatusEscrutinioAberto && a.RoundID > 0 {
				n.VoteBuf.SetActiveRound(a.RoundID)
			} else {
				n.VoteBuf.SetActiveRound(0)
			}
		}

	case TypeCedula:
		c, hash, err := UnmarshalCedula(pkt.Payload, n.SignPub)
		if err != nil {
			return nil, err
		}
		n.hasCedula = true
		n.cedula = c
		n.cedulaHash = hash
		n.cedulaRaw = append([]byte(nil), raw...)

	case TypeRecibos:
		rec, err := UnmarshalRecibos(pkt.Payload, n.SignPub)
		if err != nil {
			return nil, err
		}
		prev, exists := n.recibos[rec.RoundID]
		if !exists || rec.ReceiptsVer > prev.ReceiptsVer {
			n.recibos[rec.RoundID] = rec
			n.recibosRaw[rec.RoundID] = append([]byte(nil), raw...)
		}

	case TypeResultado:
		res, err := UnmarshalResultado(pkt.Payload, n.SignPub)
		if err != nil {
			return nil, err
		}
		if !n.hasResult || res.ResultVer > n.resultado.ResultVer {
			n.hasResult = true
			n.resultado = res
			n.resultRaw = append([]byte(nil), raw...)
		}

	case TypeVotoEnvelope:
		roundID, err := VoteEnvelopeRoundID(pkt)
		if err != nil {
			return nil, err
		}
		n.VoteBuf.Add(roundID, pkt.Header.PacketID, raw)

	case TypeValidarToken:
		if len(pkt.Payload) != TokenPayloadSize {
			return nil, ErrPacoteInvalido
		}

	case TypeSolicitacaoAcesso:
		if len(pkt.Payload) != SolicitacaoPayloadSize {
			return nil, ErrPacoteInvalido
		}

	case TypeRespostaSolicitacao:
		resp, err := UnmarshalRespostaSolicitacao(pkt.Payload, n.SignPub)
		if err != nil {
			return nil, err
		}
		if prev, ok := n.respostas[resp.PedidoID]; !ok || resp.Seq > prev.Seq {
			if !ok && len(n.respostas) >= maxRespostasGuardadas {
				clear(n.respostas)
			}
			n.respostas[resp.PedidoID] = resp
		}

	case TypeRol:
		rol, err := UnmarshalRol(pkt.Payload, n.SignPub)
		if err != nil {
			return nil, err
		}
		if !n.hasRol || rol.RolVer > n.rol.RolVer {
			n.hasRol = true
			n.rol = rol
			n.rolRaw = append([]byte(nil), raw...)
		}

	default:
		return nil, ErrPacoteInvalido
	}

	if pkt.Header.TTL <= 1 {
		return nil, nil
	}
	// Decrementa apenas o byte de TTL no cabeçalho sem re-comprimir o payload.
	relay := append([]byte(nil), raw...)
	relay[2] = pkt.Header.TTL - 1
	return relay, nil
}

// MakeSyncPacket gera o PEDIDO_SYNC atual deste nó para envio ao conectar.
func (n *RelayNode) MakeSyncPacket() ([]byte, error) {
	ps := PedidoSync{NodeEphemeralID: n.NodeID}
	if n.hasAnuncio {
		ps.StateVer = n.anuncio.StateVer
	}
	if n.hasCedula {
		copy(ps.BallotHashPrefix[:], n.cedulaHash[:4])
	}
	if n.hasAnuncio {
		if rec, ok := n.recibos[n.anuncio.RoundID]; ok {
			ps.ReceiptsVer = rec.ReceiptsVer
		}
	}
	if n.hasResult {
		ps.ResultVer = n.resultado.ResultVer
	}
	return ps.MarshalPacket(n.ElectionID).Encode()
}

// RespondToSync devolve os pacotes que este nó possui mais recentes do que o
// resumo anunciado por um vizinho.
func (n *RelayNode) RespondToSync(peer PedidoSync) [][]byte {
	var out [][]byte
	if n.hasAnuncio && n.anuncio.StateVer > peer.StateVer {
		out = append(out, append([]byte(nil), n.anuncioRaw...))
	}
	if n.hasCedula {
		var prefix [4]byte
		copy(prefix[:], n.cedulaHash[:4])
		if prefix != peer.BallotHashPrefix {
			out = append(out, append([]byte(nil), n.cedulaRaw...))
		}
	}
	if n.hasAnuncio {
		if rec, ok := n.recibos[n.anuncio.RoundID]; ok && rec.ReceiptsVer > peer.ReceiptsVer {
			out = append(out, append([]byte(nil), n.recibosRaw[n.anuncio.RoundID]...))
		}
	}
	if recTok, ok := n.recibos[0]; ok && len(recTok.Entries) > 0 {
		out = append(out, append([]byte(nil), n.recibosRaw[0]...))
	}
	if n.hasResult && n.resultado.ResultVer > peer.ResultVer {
		out = append(out, append([]byte(nil), n.resultRaw...))
	}
	if n.hasRol {
		out = append(out, append([]byte(nil), n.rolRaw...))
	}
	out = append(out, n.VoteBuf.Packets()...)
	return out
}

// RolAtual devolve o último ROL validado (nomes que podem pedir acesso).
func (n *RelayNode) RolAtual() (Rol, bool) { return n.rol, n.hasRol }

// LookupResposta devolve a última RESPOSTA_SOLICITACAO validada para o pedido.
func (n *RelayNode) LookupResposta(nonce [8]byte) (RespostaSolicitacao, bool) {
	r, ok := n.respostas[PedidoID(nonce)]
	return r, ok
}

// Anuncio devolve o último ANUNCIO_MESA validado.
func (n *RelayNode) Anuncio() (AnuncioMesa, bool) { return n.anuncio, n.hasAnuncio }

// AnuncioRaw devolve os bytes originais do último ANUNCIO_MESA validado (ou nil).
func (n *RelayNode) AnuncioRaw() []byte {
	if !n.hasAnuncio || len(n.anuncioRaw) == 0 {
		return nil
	}
	return append([]byte(nil), n.anuncioRaw...)
}

// CedulaAtual devolve a última CEDULA validada.
func (n *RelayNode) CedulaAtual() (Cedula, bool) { return n.cedula, n.hasCedula }

// ResultadoAtual devolve o último RESULTADO validado (pós-encerramento).
func (n *RelayNode) ResultadoAtual() (Resultado, bool) { return n.resultado, n.hasResult }

// LookupRecibo consulta se o recibo de um nonce já foi confirmado pela Mesa.
func (n *RelayNode) LookupRecibo(roundID uint32, nonce [8]byte) (status uint8, found bool) {
	rec, ok := n.recibos[roundID]
	if !ok {
		return 0, false
	}
	return rec.Lookup(ReceiptID(nonce))
}
