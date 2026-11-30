package bleproto

import (
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"testing"
)

func chavesDeTeste(t *testing.T) *BoardKeys {
	t.Helper()
	k, err := GenerateBoardKeys()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSolicitacaoAcessoSoAMesaAbre(t *testing.T) {
	mesa := chavesDeTeste(t)
	resposta, _ := ecdh.X25519().GenerateKey(rand.Reader)
	var replyPub [32]byte
	copy(replyPub[:], resposta.PublicKey().Bytes())
	pedido := SolicitacaoAcessoPayload{
		ElectorID:   42,
		ReplyPub:    replyPub,
		PedidoNonce: [8]byte{1, 2, 3, 4, 5, 6, 7, 8},
	}

	pkt, err := SealSolicitacaoAcesso(mesa.ElectionID, mesa.EncPub, pedido)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := pkt.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != SolicitacaoPacketSize {
		t.Fatalf("tamanho fixo esperado %d, veio %d", SolicitacaoPacketSize, len(raw))
	}
	dec, _ := DecodePacket(raw)
	got, err := OpenSolicitacaoAcesso(mesa, dec)
	if err != nil {
		t.Fatal(err)
	}
	if got != pedido {
		t.Fatalf("pedido aberto diverge: %+v", got)
	}

	outra := chavesDeTeste(t)
	outra.ElectionID = mesa.ElectionID
	if _, err := OpenSolicitacaoAcesso(outra, dec); !errors.Is(err, ErrCriptografia) {
		t.Fatalf("outra chave não deveria abrir a Solicitação: %v", err)
	}
}

func TestRespostaAprovadaSoQuemPediuAbreOToken(t *testing.T) {
	mesa := chavesDeTeste(t)
	quemPediu, _ := ecdh.X25519().GenerateKey(rand.Reader)
	intruso, _ := ecdh.X25519().GenerateKey(rand.Reader)
	var replyPub [32]byte
	copy(replyPub[:], quemPediu.PublicKey().Bytes())
	pid := PedidoID([8]byte{9, 9, 9, 9, 9, 9, 9, 9})

	resp, err := RespostaAprovada(mesa.ElectionID, pid, 7, replyPub, "K7M9")
	if err != nil {
		t.Fatal(err)
	}
	pkt, err := resp.MarshalSigned(mesa)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := pkt.Encode()
	dec, _ := DecodePacket(raw)
	got, err := UnmarshalRespostaSolicitacao(dec.Payload, mesa.SignPub)
	if err != nil {
		t.Fatal(err)
	}
	if got.PedidoID != pid || got.Seq != 7 || got.Status != SolicitacaoStatusAprovada {
		t.Fatalf("resposta diverge: %+v", got)
	}
	tok, err := got.AbrirToken(quemPediu, mesa.ElectionID)
	if err != nil || tok != "K7M9" {
		t.Fatalf("quem pediu deveria abrir o Token: tok=%q err=%v", tok, err)
	}
	if _, err := got.AbrirToken(intruso, mesa.ElectionID); err == nil {
		t.Fatal("um peer que não pediu não pode abrir o Token")
	}

	// Assinatura forjada por outra chave é rejeitada.
	falsa := chavesDeTeste(t)
	if _, err := UnmarshalRespostaSolicitacao(dec.Payload, falsa.SignPub); !errors.Is(err, ErrAssinaturaInvalida) {
		t.Fatalf("esperava assinatura inválida, veio %v", err)
	}
}

func TestRespostaSemTokenQuandoNaoAprovada(t *testing.T) {
	mesa := chavesDeTeste(t)
	pid := PedidoID([8]byte{1})
	pkt, err := (RespostaSolicitacao{PedidoID: pid, Seq: 1, Status: SolicitacaoStatusDuplicada}).MarshalSigned(mesa)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnmarshalRespostaSolicitacao(pkt.Payload, mesa.SignPub)
	if err != nil || got.Status != SolicitacaoStatusDuplicada || len(got.TokenSelado) != 0 {
		t.Fatalf("resposta inesperada: %+v err=%v", got, err)
	}
}

func TestRolAssinadoComprimidoEVersionado(t *testing.T) {
	mesa := chavesDeTeste(t)
	rol := Rol{RolVer: 3}
	for i := 0; i < 400; i++ {
		rol.Nomes = append(rol.Nomes, VotavelBLE{
			ElectorID: uint32(i + 1),
			Nome:      "Delegado de Exemplo Número " + string(rune('A'+i%26)),
			Unidade:   "UMP da Igreja Presbiteriana " + string(rune('a'+i%26)),
		})
	}
	pkt, err := rol.MarshalSigned(mesa)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := pkt.Encode()
	if err != nil {
		t.Fatalf("rol de 400 nomes deveria caber no limite de 32 KiB: %v", err)
	}
	if raw[3]&FlagCompressed == 0 {
		t.Fatal("rol deveria ir comprimido (deflate)")
	}
	dec, _ := DecodePacket(raw)
	got, err := UnmarshalRol(dec.Payload, mesa.SignPub)
	if err != nil {
		t.Fatal(err)
	}
	if got.RolVer != 3 || len(got.Nomes) != 400 || got.Nomes[399] != rol.Nomes[399] {
		t.Fatalf("rol diverge: ver=%d n=%d", got.RolVer, len(got.Nomes))
	}
	if _, err := UnmarshalRol(dec.Payload, chavesDeTeste(t).SignPub); !errors.Is(err, ErrAssinaturaInvalida) {
		t.Fatalf("rol forjado deveria ser rejeitado: %v", err)
	}
}

func TestAnuncioCarregaRecebimentoAbertoSemMudarAbertura(t *testing.T) {
	mesa := chavesDeTeste(t)
	for _, c := range []struct{ abertura, recebimento bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		pkt, err := (AnuncioMesa{StateVer: 1, AberturaDeclarada: c.abertura, SolicitacoesAbertas: c.recebimento}).MarshalSigned(mesa)
		if err != nil {
			t.Fatal(err)
		}
		got, err := UnmarshalAnuncioMesa(pkt.Payload, &mesa.SignPub)
		if err != nil {
			t.Fatal(err)
		}
		if got.AberturaDeclarada != c.abertura || got.SolicitacoesAbertas != c.recebimento {
			t.Fatalf("caso %+v: veio abertura=%v recebimento=%v", c, got.AberturaDeclarada, got.SolicitacoesAbertas)
		}
	}
}

func TestSolicitacaoForaDoRolSoAMesaAbreComOsDados(t *testing.T) {
	mesa := chavesDeTeste(t)
	resposta, _ := ecdh.X25519().GenerateKey(rand.Reader)
	var replyPub [32]byte
	copy(replyPub[:], resposta.PublicKey().Bytes())
	pedido := SolicitacaoAcessoPayload{
		ReplyPub:    replyPub,
		PedidoNonce: [8]byte{8, 7, 6, 5, 4, 3, 2, 1},
		ForaDoRol: &PedidoForaDoRol{
			Nome:       "José da Conceição",
			Unidade:    "UMP Água Viva",
			Nascimento: "2001-05-09",
			Nato:       true,
		},
	}
	pkt, err := SealSolicitacaoAcesso(mesa.ElectionID, mesa.EncPub, pedido)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := pkt.Encode()
	dec, _ := DecodePacket(raw)
	got, err := OpenSolicitacaoAcesso(mesa, dec)
	if err != nil {
		t.Fatal(err)
	}
	if got.ForaDoRol == nil || *got.ForaDoRol != *pedido.ForaDoRol ||
		got.ReplyPub != replyPub || got.PedidoNonce != pedido.PedidoNonce || got.ElectorID != 0 {
		t.Fatalf("pedido fora do rol aberto diverge: %+v / %+v", got, got.ForaDoRol)
	}
	outra := chavesDeTeste(t)
	outra.ElectionID = mesa.ElectionID
	if _, err := OpenSolicitacaoAcesso(outra, dec); !errors.Is(err, ErrCriptografia) {
		t.Fatalf("outra chave não deveria abrir: %v", err)
	}
	// Nome vazio não sai do aparelho.
	pedido.ForaDoRol.Nome = ""
	if _, err := SealSolicitacaoAcesso(mesa.ElectionID, mesa.EncPub, pedido); err == nil {
		t.Fatal("pedido fora do rol sem nome deveria ser rejeitado")
	}
}

// O `estado_flags` é lido bit a bit: bits ainda reservados (3–7) não podem
// apagar a Abertura declarada, como acontecia no decodificador antigo (`== 1`).
func TestAnuncioLeEstadoFlagsPorMascaraIgnorandoBitsReservados(t *testing.T) {
	mesa := chavesDeTeste(t)
	a := AnuncioMesa{StateVer: 1, AberturaDeclarada: true, SignPub: mesa.SignPub, EncPub: mesa.EncPub}
	unsigned, err := a.marshalUnsigned()
	if err != nil {
		t.Fatal(err)
	}
	unsigned[5] |= 0xF8 // state_ver (4B) + election_status (1B) → estado_flags
	sig := signWithDomain(mesa.SignPriv, DomainAnuncio, unsigned)
	got, err := UnmarshalAnuncioMesa(append(unsigned, sig[:]...), &mesa.SignPub)
	if err != nil {
		t.Fatal(err)
	}
	if !got.AberturaDeclarada || got.SolicitacoesAbertas || got.ForaDoRolPedeUnidade {
		t.Fatalf("bits reservados mudaram o estado: %+v", got)
	}
}
