package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Regras da Solicitação de acesso que completam o ciclo (ADR-0017, #28):
// recusa, alerta de duplicada, fora do rol, interruptor do recebimento,
// conflito com o Credenciamento manual e o resumo para o relatório.

var (
	// ErrSolicitacoesFechadas: a Mesa fechou o recebimento de Solicitações.
	ErrSolicitacoesFechadas = errors.New("a Mesa fechou as solicitações de acesso — procure a Mesa")
	// ErrCredenciadoPorSolicitacao: a Mesa tentou credenciar quem já entrou por
	// Solicitação. O remédio é reemitir o Token (a Presença não sobe e a
	// Reconciliação volta a pegar o voto do impostor).
	ErrCredenciadoPorSolicitacao = errors.New("já credenciado por Solicitação de acesso — se é a pessoa real, reemita o Token")
	// ErrUnidadeObrigatoria: fora do rol, nos Âmbitos federados, quem não é Nato
	// precisa informar a UMP Local (ou a unidade do Âmbito).
	ErrUnidadeObrigatoria = errors.New("informe a unidade (ou marque Nato)")
	ErrNomeObrigatorio    = errors.New("informe o nome")
)

// settingSolicitacoesAbertas guarda o interruptor do recebimento. Um banco por
// Eleição (ADR-0012), então a configuração já é por Eleição. Fica fora dos
// retratos: Desfazer não liga/desliga o recebimento.
const settingSolicitacoesAbertas = "solicitacoes_abertas"

// SolicitacoesAbertas diz se o recebimento de Solicitações está aberto (ligado
// por padrão).
func (s *Store) SolicitacoesAbertas(ctx context.Context) (bool, error) {
	v, err := s.GetSetting(ctx, settingSolicitacoesAbertas)
	return v != "0", err
}

// DefinirSolicitacoesAbertas abre ou fecha o recebimento. Fechar não mexe nas
// pendentes: continuam na fila para a Mesa decidir.
func (s *Store) DefinirSolicitacoesAbertas(ctx context.Context, aberto bool) error {
	v := "0"
	if aberto {
		v = "1"
	}
	return s.SetSetting(ctx, settingSolicitacoesAbertas, v)
}

func recebimentoAberto(ctx context.Context, tx *sql.Tx) (bool, error) {
	var v string
	err := tx.QueryRowContext(ctx, `SELECT value FROM setting WHERE key = ?`, settingSolicitacoesAbertas).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return v != "0", err
}

// RecusarSolicitacao recusa uma Solicitação pendente. Não é Operação do
// Histórico; quem pediu vê "Recusada — procure a Mesa" e o nome fica livre.
func (s *Store) RecusarSolicitacao(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE solicitacao SET status = 'recusada', resolvido_em = datetime('now')
		WHERE id = ? AND status = 'pendente'`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	var existe int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM solicitacao WHERE id = ?`, id).Scan(&existe)
	if existe == 0 {
		return ErrSolicitacaoNaoEncontrada
	}
	return ErrSolicitacaoNaoPendente
}

// ---------------------------------------------------------------------------
// Alertas de tentativa duplicada
// ---------------------------------------------------------------------------

// AlertaSolicitacao é uma tentativa barrada para um nome que já tinha
// Solicitação ou credenciamento.
type AlertaSolicitacao struct {
	ID        int64
	ElectorID sql.NullInt64
	Nome      string
	LocalNome string
	CriadoEm  string
}

func registrarAlertaDuplicada(ctx context.Context, tx *sql.Tx, congressID, electorID int64, nome, localNome string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO solicitacao_alerta(congress_id, elector_id, nome, local_nome) VALUES (?, ?, ?, ?)`,
		congressID, electorID, nome, localNome)
	return err
}

// AlertasSolicitacao lista as tentativas duplicadas ainda não dispensadas pela
// Mesa (mais recentes primeiro).
func (s *Store) AlertasSolicitacao(ctx context.Context, congressID int64) ([]AlertaSolicitacao, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, elector_id, nome, local_nome, strftime('%H:%M', criado_em, 'localtime')
		FROM solicitacao_alerta WHERE congress_id = ? AND dispensado = 0 ORDER BY id DESC`, congressID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlertaSolicitacao
	for rows.Next() {
		var a AlertaSolicitacao
		if err := rows.Scan(&a.ID, &a.ElectorID, &a.Nome, &a.LocalNome, &a.CriadoEm); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DispensarAlertaSolicitacao tira o alerta da tela da Mesa.
func (s *Store) DispensarAlertaSolicitacao(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE solicitacao_alerta SET dispensado = 1 WHERE id = ?`, id)
	return err
}

// ---------------------------------------------------------------------------
// Fora do rol
// ---------------------------------------------------------------------------

// ForaDoRol são os dados de quem não achou o próprio nome no rol. LocalNome é
// o nome de uma unidade cadastrada (casada sem diferenciar maiúsculas) ou um
// nome livre, criado só na aprovação.
type ForaDoRol struct {
	Nome, LocalNome, Nascimento string
	Nato                        bool
}

// normalizarForaDoRol aplica as regras do Âmbito: no local só o nome (Chamada);
// nos federados, Nato dispensa a unidade e quem não é Nato precisa dela.
func normalizarForaDoRol(ambito string, in ForaDoRol) (ForaDoRol, error) {
	in.Nome = strings.TrimSpace(in.Nome)
	in.LocalNome = strings.TrimSpace(in.LocalNome)
	in.Nascimento = strings.TrimSpace(in.Nascimento)
	if in.Nome == "" {
		return in, ErrNomeObrigatorio
	}
	if ambito == AmbitoLocal {
		in.Nato, in.LocalNome = false, ""
		return in, nil
	}
	if in.Nato {
		in.LocalNome = ""
	} else if in.LocalNome == "" {
		return in, ErrUnidadeObrigatoria
	}
	return in, nil
}

// SolicitarAcessoForaDoRol cria uma Solicitação para quem não está no rol e
// devolve a credencial de resgate. Não cria nada no rol: isso só acontece
// quando a Mesa aprova.
func (s *Store) SolicitarAcessoForaDoRol(ctx context.Context, congressID int64, in ForaDoRol) (string, error) {
	return s.solicitarForaDoRol(ctx, congressID, in, nil)
}

func (s *Store) solicitarForaDoRol(ctx context.Context, congressID int64, in ForaDoRol, vincular func(*sql.Tx, int64) error) (string, error) {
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
	var ambito string
	if err := tx.QueryRowContext(ctx, `SELECT ambito FROM congress WHERE id = ?`, congressID).Scan(&ambito); err != nil {
		return "", err
	}
	in, err = normalizarForaDoRol(ambito, in)
	if err != nil {
		return "", err
	}
	var localID sql.NullInt64
	if in.LocalNome != "" {
		var nome string
		err := tx.QueryRowContext(ctx,
			`SELECT id, nome FROM local WHERE congress_id = ? AND nivel = 0 AND lower(nome) = lower(?)`,
			congressID, in.LocalNome).Scan(&localID, &nome)
		if err == nil {
			in.LocalNome = nome
		} else if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
	}
	var nasc any
	if in.Nascimento != "" {
		nasc = in.Nascimento
	}
	var solID int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO solicitacao(congress_id, nome, local_id, local_nome, nascimento, nato, resgate_hash)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`,
		congressID, in.Nome, localID, in.LocalNome, nasc, boolToInt(in.Nato), hashResgate(resgate)).Scan(&solID); err != nil {
		return "", err
	}
	if vincular != nil {
		if err := vincular(tx, solID); err != nil {
			return "", err
		}
	}
	return resgate, tx.Commit()
}

// AprovarSolicitacaoForaDoRol aprova uma Solicitação fora do rol com os dados
// conferidos (e talvez corrigidos) pela Mesa: inclui a pessoa no rol — com a
// UMP Local existente ou criada pelo nome — e a credencia, numa só Operação do
// Histórico. Como no AprovarSolicitacao, nada sobre o Token volta a quem aprova.
func (s *Store) AprovarSolicitacaoForaDoRol(ctx context.Context, id int64, dados ElectorInput) error {
	var congressID int64
	var electorID sql.NullInt64
	var status string
	err := s.db.QueryRowContext(ctx,
		`SELECT congress_id, elector_id, status FROM solicitacao WHERE id = ?`, id).
		Scan(&congressID, &electorID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSolicitacaoNaoEncontrada
	}
	if err != nil {
		return err
	}
	if status != SolicitacaoPendente {
		return ErrSolicitacaoNaoPendente
	}
	if electorID.Valid {
		return errors.New("a solicitação já casou com um nome do rol")
	}
	cong, err := s.FirstCongress(ctx)
	if err != nil {
		return err
	}
	in, err := normalizarForaDoRol(cong.Ambito, ForaDoRol{
		Nome: dados.Nome, LocalNome: dados.LocalNome, Nascimento: dados.Nascimento, Nato: dados.Nato})
	if err != nil {
		return err
	}
	// A pessoa nova também precisa de Token livre na pilha.
	if err := s.EnsureTokens(ctx, congressID); err != nil {
		return err
	}
	desc := "Credenciou " + in.Nome + " (Solicitação de acesso)"
	if cong.Ambito == AmbitoLocal {
		desc = "Registrou na chamada: " + in.Nome + " (Solicitação de acesso)"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := recordOp(ctx, tx, desc); err != nil {
		return err
	}
	var localID sql.NullInt64
	if in.LocalNome != "" {
		err := tx.QueryRowContext(ctx,
			`SELECT id, nome FROM local WHERE congress_id = ? AND nivel = 0 AND lower(nome) = lower(?)`,
			congressID, in.LocalNome).Scan(&localID, &in.LocalNome)
		if errors.Is(err, sql.ErrNoRows) {
			err = tx.QueryRowContext(ctx,
				`INSERT INTO local(congress_id, nome, nivel) VALUES (?, ?, 0) RETURNING id`,
				congressID, in.LocalNome).Scan(&localID)
		}
		if err != nil {
			return err
		}
	}
	var nasc any
	if in.Nascimento != "" {
		nasc = in.Nascimento
	}
	var novoID int64
	if err := tx.QueryRowContext(ctx, `
		INSERT INTO elector(congress_id, nome, local_id, nato, nascimento) VALUES (?, ?, ?, ?, ?)
		RETURNING id`, congressID, in.Nome, localID, boolToInt(in.Nato), nasc).Scan(&novoID); err != nil {
		return err
	}
	code, err := credenciarTx(ctx, tx, congressID, novoID)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE solicitacao SET status = 'aprovada', resolvido_em = datetime('now'), token_entregue = ?,
		       elector_id = ?, nome = ?, local_id = ?, local_nome = ?, nascimento = ?, nato = ?
		WHERE id = ? AND status = 'pendente'`,
		code, novoID, in.Nome, localID, in.LocalNome, nasc, boolToInt(in.Nato), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSolicitacaoNaoPendente
	}
	return tx.Commit()
}

// dadosForaDoRol lê os dados enviados de uma Solicitação fora do rol, para
// aprovar sem edição.
func (s *Store) dadosForaDoRol(ctx context.Context, id int64) (ElectorInput, error) {
	var in ElectorInput
	var nasc sql.NullString
	var nato int
	err := s.db.QueryRowContext(ctx,
		`SELECT nome, local_nome, nascimento, nato FROM solicitacao WHERE id = ?`, id).
		Scan(&in.Nome, &in.LocalNome, &nasc, &nato)
	in.Nascimento, in.Nato = nasc.String, nato == 1
	return in, err
}

// ---------------------------------------------------------------------------
// Conflito com o Credenciamento manual
// ---------------------------------------------------------------------------

// credenciadoPorSolicitacaoEm devolve o horário (HH:MM, hora local) em que o
// elector foi credenciado por Solicitação, ou "" se não foi.
func (s *Store) credenciadoPorSolicitacaoEm(ctx context.Context, electorID int64) (string, error) {
	var hhmm string
	err := s.db.QueryRowContext(ctx, `
		SELECT strftime('%H:%M', resolvido_em, 'localtime') FROM solicitacao
		WHERE elector_id = ? AND status = 'aprovada' ORDER BY id DESC LIMIT 1`, electorID).Scan(&hhmm)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return hhmm, err
}

// resolverPendentesDoElector recusa, dentro de `tx`, as Solicitações pendentes
// de quem a Mesa acabou de credenciar à mão: a pessoa já tem Token, e uma
// aprovação posterior não pode entregar um segundo.
func resolverPendentesDoElector(ctx context.Context, tx *sql.Tx, electorID int64) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE solicitacao SET status = 'recusada', resolvido_em = datetime('now')
		WHERE elector_id = ? AND status = 'pendente'`, electorID)
	return err
}

// ---------------------------------------------------------------------------
// Relatório
// ---------------------------------------------------------------------------

// ResumoSolicitacoes alimenta o relatório/ata (Verificação de Poderes).
type ResumoSolicitacoes struct {
	Credenciados int // aprovadas: credenciados por Solicitação
	Recusadas    int
	Pendentes    int
}

func (s *Store) ResumoSolicitacoes(ctx context.Context, congressID int64) (ResumoSolicitacoes, error) {
	var r ResumoSolicitacoes
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(status = 'aprovada'), 0), COALESCE(SUM(status = 'recusada'), 0),
		       COALESCE(SUM(status = 'pendente'), 0)
		FROM solicitacao WHERE congress_id = ?`, congressID).Scan(&r.Credenciados, &r.Recusadas, &r.Pendentes)
	return r, err
}
