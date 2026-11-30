package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// Solicitação de acesso (ADR-0017; GLOSSARY.md). O Delegado (ou Sócio Ativo)
// pede o próprio credenciamento pelo celular; a Mesa aprova uma por vez. As
// regras vivem aqui, no store, e valem para todos os canais (Rede local e BLE).
//
// Ciclo de vida: pendente → aprovada | recusada.
//   - Criar não é Operação do Histórico; aprovar é (com retrato), então Desfazer
//     a aprovação devolve a Solicitação a pendente e a pessoa a não credenciada.
//   - Quem pediu recebe uma credencial de resgate aleatória (só o hash fica no
//     banco). Com ela consulta o status e, aprovada, recebe o Token UMA vez. A
//     aprovação não devolve nada sobre o Token a quem aprova.

// Status da Solicitação.
const (
	SolicitacaoPendente = "pendente"
	SolicitacaoAprovada = "aprovada"
	SolicitacaoRecusada = "recusada"
)

// MotivoCredenciadoPelaMesa marca a Solicitação recusada porque a Mesa
// credenciou a pessoa à mão enquanto ela esperava: é terminal, mas não é recusa
// (não conta no relatório/ata; quem pediu é orientado a usar o Token recebido).
const MotivoCredenciadoPelaMesa = "credenciado_pela_mesa"

var (
	ErrSolicitacaoNaoEncontrada = errors.New("solicitação não encontrada")
	ErrSolicitacaoNaoPendente   = errors.New("solicitação já foi resolvida")
	// ErrSolicitacaoDuplicada: o nome do rol já tem Solicitação pendente ou
	// aprovada, ou já foi credenciado — uma por nome (ADR-0017).
	ErrSolicitacaoDuplicada = errors.New("já existe solicitação ou credenciamento para este nome — procure a Mesa")
	ErrEleicaoEncerrada     = errors.New("a eleição está encerrada")
)

// Solicitacao é uma linha da fila da Mesa.
type Solicitacao struct {
	ID         int64
	ElectorID  sql.NullInt64 // nome escolhido no rol (nulo: fora do rol)
	Nome       string
	LocalNome  string
	Nascimento sql.NullString
	Nato       bool
	Status     string
	CriadoEm   string // HH:MM, hora local
}

// NoRol diz se a Solicitação casou com um nome do rol.
func (s Solicitacao) NoRol() bool { return s.ElectorID.Valid }

// ResultadoResgate é o que quem pediu enxerga: o status (e o motivo de uma
// recusada) e, só no primeiro resgate de uma aprovada, o Token.
type ResultadoResgate struct {
	Status string
	Motivo string
	Token  string
}

// horaLocal converte um `datetime('now')` do SQLite (sempre UTC) em HH:MM na
// hora local do aparelho. A conversão fica no Go, não no `'localtime'` do
// SQLite: nos apps o fuso vem de time.Local, que o app informa ao motor
// (blebridge: comando "definir_fuso_horario"). Valor que não é data volta igual.
func horaLocal(utc string) string {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", utc, time.UTC)
	if err != nil {
		return utc
	}
	return t.In(time.Local).Format("15:04")
}

func hashResgate(resgate string) string {
	sum := sha256.Sum256([]byte("votacao-ipb:resgate:" + resgate))
	return hex.EncodeToString(sum[:])
}

func novaCredencialResgate() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// SolicitarAcessoPeloRol cria uma Solicitação para um nome do rol e devolve a
// credencial de resgate (entregue só a quem pediu).
func (s *Store) SolicitarAcessoPeloRol(ctx context.Context, congressID, electorID int64) (string, error) {
	return s.solicitarPeloRol(ctx, congressID, electorID, nil)
}

// solicitarPeloRol cria a Solicitação; `vincular`, se houver, roda na mesma
// transação com o id criado (o canal BLE grava ali o vínculo do pedido).
func (s *Store) solicitarPeloRol(ctx context.Context, congressID, electorID int64, vincular func(*sql.Tx, int64) error) (string, error) {
	resgate, err := novaCredencialResgate()
	if err != nil {
		return "", err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	if err := podeSolicitar(ctx, tx, congressID); err != nil {
		return "", err
	}
	var e Elector
	var nato, credenciado, ativas int
	err = tx.QueryRowContext(ctx, `
		SELECT e.nome, e.local_id, COALESCE(l.nome, ''), e.nascimento, e.nato, e.credenciado,
		       (SELECT COUNT(*) FROM solicitacao s
		        WHERE s.elector_id = e.id AND s.status IN (?, ?))
		FROM elector e LEFT JOIN local l ON l.id = e.local_id
		WHERE e.id = ? AND e.congress_id = ?`,
		SolicitacaoPendente, SolicitacaoAprovada, electorID, congressID).
		Scan(&e.Nome, &e.LocalID, &e.LocalNome, &e.Nascimento, &nato, &credenciado, &ativas)
	if errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("não encontrado no rol")
	}
	if err != nil {
		return "", err
	}
	if credenciado == 1 || ativas > 0 {
		// Barrada, mas a tentativa vira alerta para a Mesa (ADR-0017).
		if err := registrarAlertaDuplicada(ctx, tx, congressID, electorID, e.Nome, e.LocalNome); err != nil {
			return "", err
		}
		if err := tx.Commit(); err != nil {
			return "", err
		}
		return "", ErrSolicitacaoDuplicada
	}
	var solID int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO solicitacao(congress_id, elector_id, nome, local_id, local_nome, nascimento, nato, resgate_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		congressID, electorID, e.Nome, e.LocalID, e.LocalNome, e.Nascimento, nato, hashResgate(resgate)).Scan(&solID); err != nil {
		return "", err
	}
	if vincular != nil {
		if err := vincular(tx, solID); err != nil {
			return "", err
		}
	}
	return resgate, tx.Commit()
}

// podeSolicitar confere as regras do recebimento que valem para qualquer
// Solicitação: a Eleição não pode estar encerrada (depois da Declaração de
// Abertura continua valendo — credenciais atrasadas, GTSI) e o recebimento
// precisa estar aberto pela Mesa.
func podeSolicitar(ctx context.Context, tx *sql.Tx, congressID int64) error {
	var encerrada int
	if err := tx.QueryRowContext(ctx,
		`SELECT encerrada FROM congress WHERE id = ?`, congressID).Scan(&encerrada); err != nil {
		return err
	}
	if encerrada == 1 {
		return ErrEleicaoEncerrada
	}
	aberto, err := recebimentoAberto(ctx, tx)
	if err != nil {
		return err
	}
	if !aberto {
		return ErrSolicitacoesFechadas
	}
	return nil
}

// SolicitacoesPendentes lista a fila da Mesa (mais antigas primeiro). Para quem
// está no rol, nome e unidade vêm do rol atual.
func (s *Store) SolicitacoesPendentes(ctx context.Context, congressID int64) ([]Solicitacao, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, s.elector_id, COALESCE(e.nome, s.nome),
		       CASE WHEN e.id IS NOT NULL THEN COALESCE(l.nome, '') ELSE s.local_nome END,
		       COALESCE(e.nascimento, s.nascimento), COALESCE(e.nato, s.nato), s.status, s.criado_em
		FROM solicitacao s
		LEFT JOIN elector e ON e.id = s.elector_id
		LEFT JOIN local l   ON l.id = e.local_id
		WHERE s.congress_id = ? AND s.status = ?
		ORDER BY s.id`, congressID, SolicitacaoPendente)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Solicitacao
	for rows.Next() {
		var sol Solicitacao
		var nato int
		if err := rows.Scan(&sol.ID, &sol.ElectorID, &sol.Nome, &sol.LocalNome,
			&sol.Nascimento, &nato, &sol.Status, &sol.CriadoEm); err != nil {
			return nil, err
		}
		sol.Nato = nato == 1
		sol.CriadoEm = horaLocal(sol.CriadoEm)
		out = append(out, sol)
	}
	return out, rows.Err()
}

// AprovarSolicitacao credencia quem pediu (Presença + Token), como o Credenciar
// da Mesa, numa Operação do Histórico. O Token fica guardado na Solicitação só
// até o resgate e NÃO é devolvido a quem aprova. Fora do rol, aprova com os
// dados enviados (ver AprovarSolicitacaoForaDoRol).
func (s *Store) AprovarSolicitacao(ctx context.Context, id int64) error {
	congressID, electorID, err := s.solicitacaoPendente(ctx, id)
	if err != nil {
		return err
	}
	if !electorID.Valid {
		dados, err := s.dadosForaDoRol(ctx, id)
		if err != nil {
			return err
		}
		return s.aprovarForaDoRol(ctx, id, congressID, dados)
	}
	desc := s.descCredenciar(ctx, electorID.Int64, sufixoSolicitacao)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := recordOp(ctx, tx, desc); err != nil {
		return err
	}
	// Defesa: quem já foi credenciado (ex.: pela Mesa) não ganha segundo Token.
	var credenciado int
	if err := tx.QueryRowContext(ctx, `SELECT credenciado FROM elector WHERE id = ?`,
		electorID.Int64).Scan(&credenciado); err != nil {
		return err
	}
	if credenciado == 1 {
		return ErrSolicitacaoDuplicada
	}
	if err := credenciarSolicitacaoTx(ctx, tx, id, congressID, electorID.Int64); err != nil {
		return err
	}
	return tx.Commit()
}

// sufixoSolicitacao marca no Histórico o credenciamento vindo de Solicitação.
const sufixoSolicitacao = " (Solicitação de acesso)"

// solicitacaoPendente lê o congresso e o nome do rol de uma Solicitação que
// ainda pode ser aprovada.
func (s *Store) solicitacaoPendente(ctx context.Context, id int64) (congressID int64, electorID sql.NullInt64, err error) {
	var status string
	err = s.db.QueryRowContext(ctx,
		`SELECT congress_id, elector_id, status FROM solicitacao WHERE id = ?`, id).
		Scan(&congressID, &electorID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, electorID, ErrSolicitacaoNaoEncontrada
	}
	if err == nil && status != SolicitacaoPendente {
		err = ErrSolicitacaoNaoPendente
	}
	return congressID, electorID, err
}

// credenciarSolicitacaoTx credencia `electorID` e marca a Solicitação como
// aprovada, guardando o Token até o resgate. Só sai de pendente uma vez
// (guarda contra aprovação concorrente).
func credenciarSolicitacaoTx(ctx context.Context, tx *sql.Tx, id, congressID, electorID int64) error {
	code, err := credenciarTx(ctx, tx, congressID, electorID)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE solicitacao SET status = ?, resolvido_em = datetime('now'), token_entregue = ?, elector_id = ?
		WHERE id = ? AND status = ?`,
		SolicitacaoAprovada, code, electorID, id, SolicitacaoPendente)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSolicitacaoNaoPendente
	}
	return nil
}

// RolParaSolicitacao lista os nomes do rol que podem ser escolhidos numa
// Solicitação: só os ainda não credenciados, com a unidade ao lado (homônimos).
func (s *Store) RolParaSolicitacao(ctx context.Context, congressID int64) ([]Elector, error) {
	return s.queryElectors(ctx,
		`SELECT `+electorCols+` FROM elector e`+electorJoins+`
		 WHERE e.congress_id = ? AND e.credenciado = 0 ORDER BY e.nome`, congressID)
}

// ConsultarSolicitacao devolve só o status para quem tem a credencial de
// resgate, sem consumir o Token (a tela de espera consulta a cada tick).
func (s *Store) ConsultarSolicitacao(ctx context.Context, resgate string) (string, error) {
	var status string
	err := s.db.QueryRowContext(ctx,
		`SELECT status FROM solicitacao WHERE resgate_hash = ?`, hashResgate(resgate)).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrSolicitacaoNaoEncontrada
	}
	return status, err
}

// ResgatarSolicitacao devolve o status para quem tem a credencial de resgate. Na
// primeira consulta após a aprovação devolve também o Token e o apaga da linha:
// ele aparece uma única vez.
func (s *Store) ResgatarSolicitacao(ctx context.Context, resgate string) (ResultadoResgate, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ResultadoResgate{}, err
	}
	defer tx.Rollback()
	var id int64
	var r ResultadoResgate
	var token, motivo sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT id, status, motivo, token_entregue FROM solicitacao WHERE resgate_hash = ?`,
		hashResgate(resgate)).Scan(&id, &r.Status, &motivo, &token)
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrSolicitacaoNaoEncontrada
	}
	if err != nil {
		return r, err
	}
	r.Motivo = motivo.String
	if r.Status == SolicitacaoAprovada && token.Valid {
		r.Token = token.String
		if _, err := tx.ExecContext(ctx,
			`UPDATE solicitacao SET token_entregue = NULL WHERE id = ?`, id); err != nil {
			return ResultadoResgate{}, err
		}
	}
	return r, tx.Commit()
}

// ---------------------------------------------------------------------------
// Restaurar × estado de quem pediu
// ---------------------------------------------------------------------------

// estadoEfemeroSolicitacoes é o que pertence a quem pediu, não à Mesa, e por
// isso sobrevive a um Restaurar do Histórico:
//   - pedidos pendentes feitos depois do retrato (desfazer outra coisa não pode
//     sumir com o lugar de alguém na fila);
//   - o Token de uma aprovada ainda não resgatado (fica fora dos retratos).
type estadoEfemeroSolicitacoes struct {
	pendentes []map[string]any // linhas completas (sem token_entregue)
	tokens    map[int64]string // id da aprovada → Token não resgatado
}

func lerEstadoEfemeroSolicitacoes(ctx context.Context, tx *sql.Tx) (estadoEfemeroSolicitacoes, error) {
	ef := estadoEfemeroSolicitacoes{tokens: map[int64]string{}}
	rows, err := tx.QueryContext(ctx, `
		SELECT id, congress_id, elector_id, nome, local_id, local_nome, nascimento, nato,
		       status, criado_em, resgate_hash, token_entregue
		FROM solicitacao WHERE status = ? OR token_entregue IS NOT NULL`, SolicitacaoPendente)
	if err != nil {
		return ef, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, congressID int64
		var electorID, localID sql.NullInt64
		var nome, localNome, status, criadoEm, hash string
		var nascimento, token sql.NullString
		var nato int
		if err := rows.Scan(&id, &congressID, &electorID, &nome, &localID, &localNome,
			&nascimento, &nato, &status, &criadoEm, &hash, &token); err != nil {
			return ef, err
		}
		if token.Valid {
			ef.tokens[id] = token.String
		}
		if status == SolicitacaoPendente {
			ef.pendentes = append(ef.pendentes, map[string]any{
				"id": id, "congress_id": congressID, "elector_id": electorID, "nome": nome,
				"local_id": localID, "local_nome": localNome, "nascimento": nascimento,
				"nato": nato, "criado_em": criadoEm, "resgate_hash": hash,
			})
		}
	}
	return ef, rows.Err()
}

// reaplicar devolve o estado de quem pediu depois que o retrato foi carregado.
// Um pedido pendente só volta se o retrato não tem aquela linha e se o
// congresso/nome do rol ainda existem; um Token só volta para a mesma
// Solicitação, se ela continua aprovada no retrato (mesma linha do tempo).
func (ef estadoEfemeroSolicitacoes) reaplicar(ctx context.Context, tx *sql.Tx) error {
	for id, tok := range ef.tokens {
		if _, err := tx.ExecContext(ctx, `
			UPDATE solicitacao SET token_entregue = ?
			WHERE id = ? AND status = ?
			  AND EXISTS (SELECT 1 FROM token WHERE token = ? AND entregue = 1)`,
			tok, id, SolicitacaoAprovada, tok); err != nil {
			return err
		}
	}
	for _, p := range ef.pendentes {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO solicitacao(id, congress_id, elector_id, nome, local_id, local_nome,
			                        nascimento, nato, status, criado_em, resgate_hash)
			SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
			WHERE EXISTS (SELECT 1 FROM congress WHERE id = ?)
			  AND (? IS NULL OR EXISTS (SELECT 1 FROM elector WHERE id = ? AND credenciado = 0))
			  AND (? IS NULL OR EXISTS (SELECT 1 FROM local WHERE id = ?))
			  AND NOT EXISTS (SELECT 1 FROM solicitacao WHERE id = ? OR resgate_hash = ?)
			  AND (? IS NULL OR NOT EXISTS (SELECT 1 FROM solicitacao
			        WHERE elector_id = ? AND status IN (?, ?)))`,
			p["id"], p["congress_id"], p["elector_id"], p["nome"], p["local_id"], p["local_nome"],
			p["nascimento"], p["nato"], SolicitacaoPendente, p["criado_em"], p["resgate_hash"],
			p["congress_id"],
			p["elector_id"], p["elector_id"],
			p["local_id"], p["local_id"],
			p["id"], p["resgate_hash"],
			p["elector_id"], p["elector_id"], SolicitacaoPendente, SolicitacaoAprovada); err != nil {
			return err
		}
	}
	return nil
}
