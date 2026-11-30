package bleproto

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"

	"votacao-ipb/internal/store"
)

// Solicitação de acesso pelo BLE na Mesa (ADR-0017). As regras (uma por nome,
// eleição encerrada…) ficam no store; aqui só se traduz o canal: abrir o
// pedido, criar a Solicitação na MESMA fila da Rede local, e responder com o
// status — e, aprovada, com o Token selado para quem pediu.

func (b *BoardEngine) ingestSolicitacaoLocked(ctx context.Context, pkt Packet) (IngestResult, error) {
	req, err := OpenSolicitacaoAcesso(b.keys, pkt)
	if err != nil {
		return IngestResult{}, err
	}
	pid := PedidoID(req.PedidoNonce)
	res := IngestResult{Type: TypeSolicitacaoAcesso, ReceiptID: pid}

	// Retransmissão (mesmo nonce): não cria outra Solicitação, só reemite a
	// resposta atual com novo seq para atravessar o dedupe dos relays.
	if p, ok := b.pedidos[pid]; ok {
		if err := b.emitirRespostaLocked(pid, p); err != nil {
			return IngestResult{}, err
		}
		res.Status, res.Resposta = p.status, p.raw
		return res, nil
	}

	st := b.storeFn()
	if st == nil {
		return IngestResult{}, errors.New("nenhuma eleição ativa")
	}
	cong, err := st.FirstCongress(ctx)
	if err != nil {
		return IngestResult{}, err
	}
	// Retransmissão depois de um reinício do app: o vínculo está no store.
	if v, err := st.PedidoBLE(ctx, pid[:]); err == nil {
		p := &pedidoBLE{status: statusPedidoBLE(v.Status, cong.Encerrada), tokenSelado: v.TokenSelado}
		b.pedidos[pid] = p
		if err := b.emitirRespostaLocked(pid, p); err != nil {
			return IngestResult{}, err
		}
		res.Status, res.Resposta = p.status, p.raw
		return res, nil
	} else if !errors.Is(err, store.ErrSolicitacaoNaoEncontrada) {
		return IngestResult{}, err
	}

	p := &pedidoBLE{}
	if req.ForaDoRol != nil {
		f := req.ForaDoRol
		err = st.SolicitarAcessoForaDoRolBLE(ctx, cong.ID, store.ForaDoRol{
			Nome: f.Nome, LocalNome: f.Unidade, Nascimento: f.Nascimento, Nato: f.Nato,
		}, pid[:], req.ReplyPub[:])
	} else {
		err = st.SolicitarAcessoPeloRolBLE(ctx, cong.ID, int64(req.ElectorID), pid[:], req.ReplyPub[:])
	}
	switch {
	case err == nil:
		p.status = SolicitacaoStatusPendente
		res.NovaSolicitacao = true
	case errors.Is(err, store.ErrSolicitacaoDuplicada):
		p.status = SolicitacaoStatusDuplicada
	case errors.Is(err, store.ErrSolicitacoesFechadas):
		p.status = SolicitacaoStatusFechada
	case errors.Is(err, store.ErrEleicaoEncerrada):
		p.status = SolicitacaoStatusEncerrada
	default:
		// Fora do rol sem nome/unidade, nome que não está no rol…
		p.status = SolicitacaoStatusInvalida
	}
	b.pedidos[pid] = p
	if err := b.emitirRespostaLocked(pid, p); err != nil {
		return IngestResult{}, err
	}
	res.Status, res.Resposta = p.status, p.raw
	return res, nil
}

// statusPedidoBLE traduz o status da Solicitação no store para a resposta. Uma
// pendente com a Eleição encerrada é ENCERRADA (volta a PENDENTE se reabrir);
// Solicitação sumida (Restaurar) é INVALIDA.
func statusPedidoBLE(status string, encerrada bool) uint8 {
	switch status {
	case store.SolicitacaoPendente:
		if encerrada {
			return SolicitacaoStatusEncerrada
		}
		return SolicitacaoStatusPendente
	case store.SolicitacaoAprovada:
		return SolicitacaoStatusAprovada
	case store.SolicitacaoRecusada:
		return SolicitacaoStatusRecusada
	}
	return SolicitacaoStatusInvalida
}

func (b *BoardEngine) emitirRespostaLocked(pid [8]byte, p *pedidoBLE) error {
	b.respSeq++
	resp := RespostaSolicitacao{PedidoID: pid, Seq: b.respSeq, Status: p.status, TokenSelado: p.tokenSelado}
	pkt, err := resp.MarshalSigned(b.keys)
	if err != nil {
		return err
	}
	raw, err := pkt.Encode()
	if err != nil {
		return err
	}
	p.raw = raw
	return nil
}

// AtualizarSolicitacoes confere no store o status dos pedidos vindos pelo BLE
// (aprovados, recusados, editados ou desfeitos pela Mesa no app OU pela Rede
// local; Eleição encerrada/reaberta) e devolve as RESPOSTA_SOLICITACAO que
// mudaram, prontas para difusão. Na aprovação resgata o Token (que sai do
// banco) e guarda só a versão selada para a chave de quem pediu.
func (b *BoardEngine) AtualizarSolicitacoes(ctx context.Context) ([][]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.storeFn()
	if st == nil {
		return nil, errors.New("nenhuma eleição ativa")
	}
	cong, err := st.FirstCongress(ctx)
	if err != nil {
		return nil, err
	}
	vinculos, err := st.PedidosBLE(ctx)
	if err != nil {
		return nil, err
	}
	var out [][]byte
	for _, v := range vinculos {
		var pid [8]byte
		copy(pid[:], v.PedidoID)
		novo := statusPedidoBLE(v.Status, cong.Encerrada)
		selado := v.TokenSelado
		if novo == SolicitacaoStatusAprovada {
			var replyPub [32]byte
			copy(replyPub[:], v.ReplyPub)
			entregue, err := st.EntregarTokenBLE(ctx, v.PedidoID, func(token string) ([]byte, error) {
				resp, err := RespostaAprovada(b.keys.ElectionID, pid, 0, replyPub, token)
				selado = resp.TokenSelado
				return resp.TokenSelado, err
			})
			if err != nil {
				return out, err
			}
			if !entregue && selado == nil {
				continue // aprovada sem Token a entregar (não deveria ocorrer)
			}
		} else {
			selado = nil
		}
		p, ok := b.pedidos[pid]
		if ok && p.status == novo && bytes.Equal(p.tokenSelado, selado) {
			continue
		}
		if !ok {
			p = &pedidoBLE{}
			b.pedidos[pid] = p
		}
		p.status, p.tokenSelado = novo, selado
		if err := b.emitirRespostaLocked(pid, p); err != nil {
			return out, err
		}
		out = append(out, append([]byte(nil), p.raw...))
	}
	return out, nil
}

// rebuildRolLocked difunde os nomes que ainda podem pedir acesso; rol_ver só
// cresce quando o conteúdo muda.
func (b *BoardEngine) rebuildRolLocked(ctx context.Context, st *store.Store, congID int64) error {
	electors, err := st.RolParaSolicitacao(ctx, congID)
	if err != nil {
		return err
	}
	rol := Rol{Nomes: make([]VotavelBLE, 0, len(electors))}
	for _, e := range electors {
		rol.Nomes = append(rol.Nomes, VotavelBLE{ElectorID: uint32(e.ID), Nome: e.Nome, Unidade: unidadeDe(e)})
	}
	canon, err := rol.marshalUnsigned()
	if err != nil {
		return err
	}
	hash := sha256.Sum256(canon)
	if b.rolRaw != nil && hash == b.rolHash {
		return nil
	}
	b.rolVer++
	rol.RolVer = b.rolVer
	pkt, err := rol.MarshalSigned(b.keys)
	if err != nil {
		return err
	}
	raw, err := pkt.Encode()
	if err != nil {
		return err
	}
	b.rolHash, b.rolRaw = hash, raw
	return nil
}

// RolPacket devolve os bytes do ROL assinado atual.
func (b *BoardEngine) RolPacket() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.rolRaw...)
}

// RolVer devolve a versão do ROL atual (para difundir só quando muda).
func (b *BoardEngine) RolVer() uint32 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rolVer
}

func unidadeDe(e store.Elector) string {
	switch {
	case e.SubLocalNome != "" && e.LocalNome != "":
		return e.SubLocalNome + " · " + e.LocalNome
	case e.SubLocalNome != "":
		return e.SubLocalNome
	}
	return e.LocalNome
}
