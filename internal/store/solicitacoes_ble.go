package store

import (
	"context"
	"database/sql"
	"errors"
)

// Canal BLE da Solicitação de acesso (ADR-0017, #30). A Mesa resgata o Token
// em nome de quem pediu pela malha e o guarda só selado para a chave de
// resposta do aparelho. O vínculo pedido_id ↔ Solicitação fica no banco para
// que um reinício do app da Mesa não perca quem está esperando.
//
// No canal BLE quem prova a posse do pedido é a chave X25519 de resposta (só o
// aparelho abre o Token selado), por isso a credencial de resgate aleatória da
// Rede local não é guardada: o vínculo aponta direto para o id da Solicitação.

// PedidoBLE é o vínculo de um pedido da malha com a sua Solicitação.
type PedidoBLE struct {
	PedidoID      []byte
	SolicitacaoID int64
	ReplyPub      []byte
	// Status da Solicitação ("" se ela sumiu num Restaurar).
	Status string
	// TokenSelado só enquanto a Solicitação estiver aprovada.
	TokenSelado []byte
}

func vincularPedidoBLE(ctx context.Context, pedidoID, replyPub []byte) func(*sql.Tx, int64) error {
	return func(tx *sql.Tx, solID int64) error {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO solicitacao_ble(pedido_id, solicitacao_id, reply_pub) VALUES (?, ?, ?)`,
			pedidoID, solID, replyPub)
		return err
	}
}

// SolicitarAcessoPeloRolBLE cria a Solicitação de um nome do rol vinda pela
// malha (mesmas regras de SolicitarAcessoPeloRol) e grava o vínculo do pedido
// na mesma transação.
func (s *Store) SolicitarAcessoPeloRolBLE(ctx context.Context, congressID, electorID int64, pedidoID, replyPub []byte) error {
	_, err := s.solicitarPeloRol(ctx, congressID, electorID, vincularPedidoBLE(ctx, pedidoID, replyPub))
	return err
}

// SolicitarAcessoForaDoRolBLE é o mesmo para quem não achou o nome no rol.
func (s *Store) SolicitarAcessoForaDoRolBLE(ctx context.Context, congressID int64, in ForaDoRol, pedidoID, replyPub []byte) error {
	_, err := s.solicitarForaDoRol(ctx, congressID, in, vincularPedidoBLE(ctx, pedidoID, replyPub))
	return err
}

const selectPedidoBLE = `
	SELECT b.pedido_id, b.solicitacao_id, b.reply_pub, COALESCE(s.status, ''),
	       CASE WHEN s.status = '` + SolicitacaoAprovada + `' THEN b.token_selado END
	FROM solicitacao_ble b LEFT JOIN solicitacao s ON s.id = b.solicitacao_id`

func scanPedidoBLE(sc interface{ Scan(...any) error }) (PedidoBLE, error) {
	var p PedidoBLE
	err := sc.Scan(&p.PedidoID, &p.SolicitacaoID, &p.ReplyPub, &p.Status, &p.TokenSelado)
	return p, err
}

// PedidoBLE devolve o vínculo de um pedido (ErrSolicitacaoNaoEncontrada se o
// pedido nunca criou Solicitação).
func (s *Store) PedidoBLE(ctx context.Context, pedidoID []byte) (PedidoBLE, error) {
	p, err := scanPedidoBLE(s.db.QueryRowContext(ctx, selectPedidoBLE+` WHERE b.pedido_id = ?`, pedidoID))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrSolicitacaoNaoEncontrada
	}
	return p, err
}

// PedidosBLE lista todos os pedidos vinculados (ordem do pedido_id). Antes,
// descarta as versões seladas de Solicitações que deixaram de estar aprovadas
// (Desfazer): o Token antigo voltou para a pilha e não pode seguir guardado.
func (s *Store) PedidosBLE(ctx context.Context) ([]PedidoBLE, error) {
	if _, err := s.db.ExecContext(ctx, `
		UPDATE solicitacao_ble SET token_selado = NULL
		WHERE token_selado IS NOT NULL AND NOT EXISTS (
			SELECT 1 FROM solicitacao s WHERE s.id = solicitacao_id AND s.status = '`+SolicitacaoAprovada+`')`); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, selectPedidoBLE+` ORDER BY b.pedido_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PedidoBLE
	for rows.Next() {
		p, err := scanPedidoBLE(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// EntregarTokenBLE resgata o Token de uma Solicitação aprovada vinda pela
// malha, sela-o com `selar` e guarda só a versão selada — tudo numa transação:
// ou o Token em claro sai do banco já selado, ou nada muda. Devolve false se
// não havia Token a entregar (já selado antes, ou não aprovada).
func (s *Store) EntregarTokenBLE(ctx context.Context, pedidoID []byte, selar func(token string) ([]byte, error)) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var solID int64
	var token sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT s.id, s.token_entregue FROM solicitacao_ble b JOIN solicitacao s ON s.id = b.solicitacao_id
		WHERE b.pedido_id = ? AND s.status = '`+SolicitacaoAprovada+`'`, pedidoID).Scan(&solID, &token)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !token.Valid) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	selado, err := selar(token.String)
	if err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE solicitacao SET token_entregue = NULL WHERE id = ?`, solID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE solicitacao_ble SET token_selado = ? WHERE pedido_id = ?`, selado, pedidoID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// ProximaVersaoBLE incrementa e devolve um contador monotônico da Mesa BLE
// (state_ver, rol_ver, seq das respostas). Fica em `setting`, fora dos
// retratos: Desfazer/Restaurar e reinícios do app nunca o fazem recuar, e os
// relays continuam aceitando as difusões novas.
func (s *Store) ProximaVersaoBLE(ctx context.Context, nome string) (uint32, error) {
	key := "ble_ver_" + nome
	var v uint32
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO setting(key, value) VALUES (?, '1')
		ON CONFLICT(key) DO UPDATE SET value = CAST(CAST(value AS INTEGER) + 1 AS TEXT)
		RETURNING CAST(value AS INTEGER)`, key).Scan(&v)
	return v, err
}
