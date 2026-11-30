package store

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
)

// Vínculo persistido entre o pedido recebido pelo BLE Mesh e a Solicitação
// (#30): sobrevive ao reinício do app da Mesa sem guardar o Token em claro.

var (
	pedidoA = []byte{1, 2, 3, 4, 5, 6, 7, 8}
	replyA  = bytes.Repeat([]byte{0xAA}, 32)
)

func TestPedidoBLE_SobreviveAoReinicioEEntregaOTokenSoSelado(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "e.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cong, _ := st.SetupCongress(ctx, AmbitoFederacao, "UMP", "PRNT", 2026, nil)
	central, _ := st.AddLocal(ctx, cong, "IP Central", 0)
	ana, _ := st.AddElector(ctx, cong, "Ana", &central, nil, false, "1999-01-01")
	if err := st.GenerateTokens(ctx, cong, 5); err != nil {
		t.Fatal(err)
	}

	if err := st.SolicitarAcessoPeloRolBLE(ctx, cong, ana, pedidoA, replyA); err != nil {
		t.Fatal(err)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if len(pend) != 1 {
		t.Fatalf("pedido BLE deveria entrar na fila única: %+v", pend)
	}
	if err := st.AprovarSolicitacao(ctx, pend[0].ID); err != nil {
		t.Fatal(err)
	}
	st.Close()

	// "Reinício" do app: reabre o mesmo arquivo.
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p, err := st.PedidoBLE(ctx, pedidoA)
	if err != nil {
		t.Fatalf("o vínculo do pedido deveria sobreviver ao reinício: %v", err)
	}
	if p.Status != SolicitacaoAprovada || !bytes.Equal(p.ReplyPub, replyA) || p.SolicitacaoID != pend[0].ID {
		t.Fatalf("vínculo inesperado: %+v", p)
	}

	var visto string
	entregue, err := st.EntregarTokenBLE(ctx, pedidoA, func(tok string) ([]byte, error) {
		visto = tok
		return []byte("selado:" + tok), nil
	})
	if err != nil || !entregue || len(visto) != 4 {
		t.Fatalf("esperava selar o Token aprovado: entregue=%v err=%v tok=%q", entregue, err, visto)
	}
	// O Token em claro saiu do banco; só a versão selada fica.
	var claro any
	st.db.QueryRowContext(ctx, `SELECT token_entregue FROM solicitacao WHERE id = ?`, pend[0].ID).Scan(&claro)
	if claro != nil {
		t.Fatalf("o Token em claro não pode ficar no banco depois de selado: %v", claro)
	}
	if p, _ := st.PedidoBLE(ctx, pedidoA); string(p.TokenSelado) != "selado:"+visto {
		t.Fatalf("a versão selada deveria persistir: %+v", p)
	}
	// Segunda entrega: nada novo a selar, a versão guardada continua.
	if entregue, _ := st.EntregarTokenBLE(ctx, pedidoA, func(string) ([]byte, error) {
		t.Fatal("não há Token novo para selar")
		return nil, nil
	}); entregue {
		t.Fatal("o Token sai do banco uma única vez")
	}
	if lista, _ := st.PedidosBLE(ctx); len(lista) != 1 || string(lista[0].TokenSelado) != "selado:"+visto {
		t.Fatalf("PedidosBLE deveria listar o pedido com a versão selada: %+v", lista)
	}

	// Desfazer a aprovação: o selado antigo deixa de valer.
	if err := st.UndoLast(ctx); err != nil {
		t.Fatal(err)
	}
	if lista, _ := st.PedidosBLE(ctx); len(lista) != 1 || lista[0].Status != SolicitacaoPendente || lista[0].TokenSelado != nil {
		t.Fatalf("depois de Desfazer o pedido volta a pendente sem Token selado: %+v", lista)
	}
}

func TestPedidoBLE_ForaDoRolEDuplicadaSemVinculo(t *testing.T) {
	ctx := context.Background()
	st, cong, ids := setupSolicitacao(t)
	if err := st.SolicitarAcessoForaDoRolBLE(ctx, cong, ForaDoRol{Nome: "Zé Novo", LocalNome: "IP Central"}, pedidoA, replyA); err != nil {
		t.Fatal(err)
	}
	p, err := st.PedidoBLE(ctx, pedidoA)
	if err != nil || p.Status != SolicitacaoPendente {
		t.Fatalf("pedido fora do rol deveria ficar vinculado e pendente: %+v %v", p, err)
	}
	pend, _ := st.SolicitacoesPendentes(ctx, cong)
	if len(pend) != 1 || pend[0].NoRol() || pend[0].LocalNome != "IP Central" {
		t.Fatalf("fila inesperada: %+v", pend)
	}
	// Regras do #28 valem pelo BLE: sem unidade (e sem Nato) é barrado.
	outro := []byte{9, 9, 9, 9, 9, 9, 9, 9}
	if err := st.SolicitarAcessoForaDoRolBLE(ctx, cong, ForaDoRol{Nome: "Sem Unidade"}, outro, replyA); err != ErrUnidadeObrigatoria {
		t.Fatalf("esperava ErrUnidadeObrigatoria, veio %v", err)
	}
	if err := st.SolicitarAcessoPeloRolBLE(ctx, cong, ids["Ana"], outro, replyA); err != nil {
		t.Fatal(err)
	}
	terceiro := []byte{7, 7, 7, 7, 7, 7, 7, 7}
	if err := st.SolicitarAcessoPeloRolBLE(ctx, cong, ids["Ana"], terceiro, replyA); err != ErrSolicitacaoDuplicada {
		t.Fatalf("esperava ErrSolicitacaoDuplicada, veio %v", err)
	}
	if _, err := st.PedidoBLE(ctx, terceiro); err != ErrSolicitacaoNaoEncontrada {
		t.Fatalf("pedido barrado não cria vínculo: %v", err)
	}
}

func TestSeqRespostaBLE_CresceEntreReinicios(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "e.db")
	st, _ := Open(path)
	a, _ := st.ProximaVersaoBLE(ctx, "resposta_seq")
	b, _ := st.ProximaVersaoBLE(ctx, "resposta_seq")
	st.Close()
	st, _ = Open(path)
	defer st.Close()
	c, err := st.ProximaVersaoBLE(ctx, "resposta_seq")
	if err != nil || !(a < b && b < c) {
		t.Fatalf("versões BLE deveriam crescer mesmo após reabrir: %d %d %d (%v)", a, b, c, err)
	}
}
