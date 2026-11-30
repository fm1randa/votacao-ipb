package bleproto

import (
	"context"
	"crypto/sha256"
	"errors"
	"sort"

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
	p := &pedidoBLE{replyPub: req.ReplyPub}
	resgate, err := st.SolicitarAcessoPeloRol(ctx, cong.ID, int64(req.ElectorID))
	switch {
	case err == nil:
		p.resgate = resgate
		p.status = SolicitacaoStatusPendente
		res.NovaSolicitacao = true
	case errors.Is(err, store.ErrSolicitacaoDuplicada):
		p.status = SolicitacaoStatusDuplicada
	case errors.Is(err, store.ErrSolicitacoesFechadas):
		p.status = SolicitacaoStatusFechada
	case errors.Is(err, store.ErrEleicaoEncerrada):
		p.status = SolicitacaoStatusEncerrada
	default:
		p.status = SolicitacaoStatusInvalida
	}
	b.pedidos[pid] = p
	if err := b.emitirRespostaLocked(pid, p); err != nil {
		return IngestResult{}, err
	}
	res.Status, res.Resposta = p.status, p.raw
	return res, nil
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
// (aprovados ou desfeitos pela Mesa no app OU pela Rede local) e devolve as
// RESPOSTA_SOLICITACAO que mudaram, prontas para difusão. Na aprovação resgata
// o Token (que sai do banco) e o guarda só selado para a chave de quem pediu.
func (b *BoardEngine) AtualizarSolicitacoes(ctx context.Context) ([][]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.storeFn()
	if st == nil {
		return nil, errors.New("nenhuma eleição ativa")
	}
	pids := make([][8]byte, 0, len(b.pedidos))
	for pid, p := range b.pedidos {
		if p.resgate != "" {
			pids = append(pids, pid)
		}
	}
	sort.Slice(pids, func(i, j int) bool { return string(pids[i][:]) < string(pids[j][:]) })

	var out [][]byte
	for _, pid := range pids {
		p := b.pedidos[pid]
		status, err := st.ConsultarSolicitacao(ctx, p.resgate)
		novo := SolicitacaoStatusInvalida
		switch {
		case errors.Is(err, store.ErrSolicitacaoNaoEncontrada):
		case err != nil:
			return out, err
		case status == store.SolicitacaoPendente:
			novo = SolicitacaoStatusPendente
		case status == store.SolicitacaoAprovada:
			novo = SolicitacaoStatusAprovada
		case status == store.SolicitacaoRecusada:
			novo = SolicitacaoStatusRecusada
		}
		mudou := novo != p.status
		if novo == SolicitacaoStatusAprovada {
			// Resgata sempre: depois de Desfazer + nova aprovação o Token é outro.
			r, err := st.ResgatarSolicitacao(ctx, p.resgate)
			if err != nil {
				return out, err
			}
			if r.Token != "" {
				resp, err := RespostaAprovada(b.keys.ElectionID, pid, 0, p.replyPub, r.Token)
				if err != nil {
					return out, err
				}
				p.tokenSelado = resp.TokenSelado
				mudou = true
			}
			if p.tokenSelado == nil {
				continue // aprovada sem Token a entregar (não deveria ocorrer)
			}
		} else {
			p.tokenSelado = nil
		}
		if !mudou {
			continue
		}
		p.status = novo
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
