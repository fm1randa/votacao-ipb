package bleproto

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"testing"

	_ "modernc.org/sqlite"
)

// TestSigiloBLE_MalhaNaoVazaENemAposEncerrar valida as duas frentes de sigilo
// da ADR-0016 + ADR-0013:
//
//  1. Em trânsito na malha BLE: envelopes cifrados não expõem token, votado nem
//     receipt_id; reenvios do mesmo voto produzem ciphertexts e packet_id
//     totalmente distintos (sem correlação por relays).
//  2. Após o encerramento do escrutínio: tanto o banco SQLite (.db inteiro,
//     via salt anulada da ADR-0013) quanto a RAM do BoardEngine (ramSalt zerado,
//     mapas de recibos limpos) têm ZERO vínculo pessoa/token/recibo ↔ voto.
func TestSigiloBLE_MalhaNaoVazaENemAposEncerrar(t *testing.T) {
	ctx := context.Background()
	st, dbPath, cong, toks, ids := setupEleicaoTeste(t)
	pos, _ := st.Positions(ctx, cong)
	r, err := st.AbrirCargo(ctx, cong, pos[0].ID, nil)
	if err != nil {
		t.Fatal(err)
	}

	keys, err := GenerateBoardKeys()
	if err != nil {
		t.Fatal(err)
	}
	mesa, err := NewBoardEngineForStore(st, keys, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := mesa.SyncFromStore(ctx); err != nil {
		t.Fatal(err)
	}

	// Emite 3 votos via BLE: Ana->Bruno, Caio->Bruno, Dora->branco,
	// além de uma retransmissão do voto de Ana (mesmo receipt_nonce).
	anaNonce := randNonce(t)
	caioNonce := randNonce(t)
	doraNonce := randNonce(t)

	anaPkt1, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Ana"], Kind: VoteCandidato, VoteeID: uint32(ids["Bruno"]), ReceiptNonce: anaNonce,
	})
	anaPkt2, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Ana"], Kind: VoteCandidato, VoteeID: uint32(ids["Bruno"]), ReceiptNonce: anaNonce,
	})
	caioPkt, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Caio"], Kind: VoteCandidato, VoteeID: uint32(ids["Bruno"]), ReceiptNonce: caioNonce,
	})
	doraPkt, _ := SealVoteEnvelope(keys.ElectionID, keys.EncPub, VotoPayload{
		RoundID: uint32(r.ID), Token: toks["Dora"], Kind: VoteBranco, ReceiptNonce: doraNonce,
	})

	anaRaw1, _ := anaPkt1.Encode()
	anaRaw2, _ := anaPkt2.Encode()
	caioRaw, _ := caioPkt.Encode()
	doraRaw, _ := doraPkt.Encode()

	// --- Frente 1: sigilo em trânsito na malha -----------------------------
	// Dois envios idênticos produzem ciphertexts e packet_id distintos.
	if bytes.Equal(anaRaw1, anaRaw2) {
		t.Fatal("retransmissão com nova chave efêmera não pode gerar bytes idênticos")
	}
	if anaPkt1.Header.PacketID == anaPkt2.Header.PacketID {
		t.Fatal("retransmissão precisa de packet_id distinto para atravessar o DedupeCache")
	}
	// Token em claro e receipt_id público não aparecem no envelope na malha.
	anaRID := ReceiptID(anaNonce)
	if bytes.Contains(anaRaw1, []byte(toks["Ana"])) {
		t.Fatal("VAZAMENTO NA MALHA: token apareceu em claro no VOTO_ENVELOPE")
	}
	if bytes.Contains(anaRaw1, anaRID[:]) || bytes.Contains(anaRaw1, anaNonce[:]) {
		t.Fatal("VAZAMENTO NA MALHA: receipt_id ou receipt_nonce apareceu em claro no VOTO_ENVELOPE")
	}

	// Ingere todos os votos na Mesa.
	for _, raw := range [][]byte{anaRaw1, anaRaw2, caioRaw, doraRaw} {
		if _, err := mesa.IngestPacket(ctx, raw); err != nil {
			t.Fatal(err)
		}
	}

	// Enquanto o escrutínio está aberto, a Mesa mantém segredos voláteis em RAM.
	if !mesa.HasRoundSecrets() {
		t.Fatal("esperava segredos de escrutínio aberto presentes em RAM antes do encerramento")
	}

	// --- Frente 2: fecho do sigilo após encerrar (ADR-0013 + RAM zero) -----
	if _, err := st.EncerrarEscrutinio(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	if err := mesa.SyncFromStore(ctx); err != nil {
		t.Fatal(err)
	}

	if mesa.HasRoundSecrets() {
		t.Fatal("VAZAMENTO EM RAM: ramSalt ou mapas de recibos permaneceram em memória após encerrar")
	}
	if mesa.RecibosPacket(uint32(r.ID)) != nil {
		t.Fatal("VAZAMENTO EM RAM: lote RECIBOS do escrutínio encerrado ainda está disponível")
	}

	// Verifica o arquivo .db inteiro em modo somente-leitura (mesmo critério da ADR-0013).
	if linked := countDeanonymizableVotes(t, dbPath); linked != 0 {
		t.Fatalf("VAZAMENTO NO SQLITE: %d cédulas religáveis a pessoas após encerrar", linked)
	}
}

func countDeanonymizableVotes(t *testing.T, dbPath string) int {
	t.Helper()
	ro, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	ctx := context.Background()

	linked := map[int64]bool{}
	rows, err := ro.QueryContext(ctx, `SELECT id, vote_key_salt FROM round WHERE vote_key_salt IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var rid int64
		var salt []byte
		if err := rows.Scan(&rid, &salt); err != nil || len(salt) == 0 {
			continue
		}
		keyToVote := map[string]int64{}
		vr, err := ro.QueryContext(ctx, `SELECT id, vote_key FROM vote WHERE round_id = ?`, rid)
		if err != nil {
			t.Fatal(err)
		}
		for vr.Next() {
			var vid int64
			var vk string
			if err := vr.Scan(&vid, &vk); err == nil {
				keyToVote[vk] = vid
			}
		}
		vr.Close()

		tr, err := ro.QueryContext(ctx, `
			SELECT t.token FROM token t
			JOIN operation o ON o.criado_em = t.entregue_em AND o.descricao LIKE 'Credenciou %'
			WHERE t.entregue = 1`)
		if err != nil {
			t.Fatal(err)
		}
		for tr.Next() {
			var tok string
			if err := tr.Scan(&tok); err != nil {
				continue
			}
			mac := hmac.New(sha256.New, salt)
			mac.Write([]byte(tok))
			if vid, ok := keyToVote[hex.EncodeToString(mac.Sum(nil))]; ok {
				linked[vid] = true
			}
		}
		tr.Close()
	}
	return len(linked)
}
