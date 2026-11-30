package blebridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"votacao-ipb/internal/bleproto"
	"votacao-ipb/internal/store"
)

const (
	settingBLESignSeed = "ble_sign_seed"
	settingBLEEncSeed  = "ble_enc_seed"
)

// ElectionListItem representa uma Eleição salva em disco (ADR-0012).
type ElectionListItem struct {
	File        string `json:"file"`
	Nome        string `json:"nome"`
	Ambito      string `json:"ambito"`
	Sociedade   string `json:"sociedade"`
	Ano         int    `json:"ano"`
	Aberta      bool   `json:"aberta"`
	Encerrada   bool   `json:"encerrada"`
	Votantes    int    `json:"votantes"`
	Operacoes   int    `json:"operacoes"`
	Ativa       bool   `json:"ativa"`
	Configurada bool   `json:"configurada"`
}

// TerminologiaSnapshot adapta os rótulos da UI ao Âmbito × Sociedade do GTSI
// (GLOSSARY.md — ex.: Plenária/Sócio Ativo/Chamada vs Congresso/Delegado/Credenciamento).
type TerminologiaSnapshot struct {
	Evento         string `json:"evento"`
	Votante        string `json:"votante"`
	Votantes       string `json:"votantes"`
	Credenciamento string `json:"credenciamento"`
	Unidade        string `json:"unidade"`
	UsaUnidades    bool   `json:"usa_unidades"`
}

// CongressSnapshot resume os metadados da Eleição aberta na Mesa.
type CongressSnapshot struct {
	ID                int64  `json:"id"`
	Arquivo           string `json:"arquivo"`
	Ambito            string `json:"ambito"`
	Sociedade         string `json:"sociedade"`
	Nome              string `json:"nome"`
	Ano               int    `json:"ano"`
	AberturaDeclarada bool   `json:"abertura_declarada"`
	Encerrada         bool   `json:"encerrada"`
}

// QuorumSnapshot projeta store.QuorumInfo para a tela da Mesa.
type QuorumSnapshot struct {
	Ambito          string `json:"ambito"`
	Ok              bool   `json:"ok"`
	Presentes       int    `json:"presentes"`
	Credenciados    int    `json:"credenciados"`
	RolTotal        int    `json:"rol_total"`
	UnidadesTotal   int    `json:"unidades_total"`
	UnidadesRepr    int    `json:"unidades_repr"`
	Elegiveis       int    `json:"elegiveis"`
	CargosAtivos    int    `json:"cargos_ativos"`
	ElegiveisOk     bool   `json:"elegiveis_ok"`
	TokensEntregues int    `json:"tokens_entregues"`
	Reemissoes      int    `json:"reemissoes"`
}

// LocalSnapshot representa uma unidade (UMP Local, Federação ou Sinodal).
type LocalSnapshot struct {
	ID   int64  `json:"id"`
	Nome string `json:"nome"`
}

// ElectorSnapshot representa uma pessoa do rol no Credenciamento/Chamada.
type ElectorSnapshot struct {
	ID          int64  `json:"id"`
	Nome        string `json:"nome"`
	LocalNome   string `json:"local_nome"`
	Nato        bool   `json:"nato"`
	Nascimento  string `json:"nascimento"`
	Credenciado bool   `json:"credenciado"`
	Presente    bool   `json:"presente"`
	// HH:MM em que entrou por Solicitação de acesso ("" se não entrou).
	CredenciadoPorSolicitacaoEm string `json:"credenciado_por_solicitacao_em,omitempty"`
}

// PositionSnapshot representa um Cargo da Diretoria na Mesa.
type PositionSnapshot struct {
	ID                int64  `json:"id"`
	Nome              string `json:"nome"`
	Role              string `json:"role"`
	Seq               int    `json:"seq"`
	Status            string `json:"status"` // pendente | em_eleicao | decidido
	EleitoNome        string `json:"eleito_nome"`
	UltimoEscrutinio  int    `json:"ultimo_escrutinio"`
	PodeAbrir         bool   `json:"pode_abrir"`
	PodeProximoTurno  bool   `json:"pode_proximo_turno"`
	AtribuicaoRef     string `json:"atribuicao_ref"`
}

// BoardManagementSnapshot concentra todo o estado operacional da Mesa na Fase 3.
type BoardManagementSnapshot struct {
	Congress   CongressSnapshot     `json:"congress"`
	Termos     TerminologiaSnapshot `json:"termos"`
	Quorum     QuorumSnapshot       `json:"quorum"`
	Locals     []LocalSnapshot      `json:"locals"`
	Electors   []ElectorSnapshot    `json:"electors"`
	Positions  []PositionSnapshot   `json:"positions"`
	HasOpenRnd bool                 `json:"has_open_round"`
	CanUndo    bool                 `json:"can_undo"`
	LastOpDesc string               `json:"last_op_desc"`
	// Fila única de Solicitações de acesso pendentes (BLE + Rede local).
	Solicitacoes []SolicitacaoFilaSnapshot `json:"solicitacoes"`
	// Interruptor do recebimento de Solicitações (ligado por padrão).
	SolicitacoesAbertas bool `json:"solicitacoes_abertas"`
	// Tentativas duplicadas ainda não dispensadas (mais recentes primeiro).
	AlertasSolicitacao []AlertaSolicitacaoSnapshot `json:"alertas_solicitacao"`
	// Resumo para o relatório (credenciados por Solicitação, recusadas, pendentes).
	ResumoSolicitacoes ResumoSolicitacoesSnapshot `json:"resumo_solicitacoes"`
}

// AtribuicaoSnapshot devolve o artigo do GTSI para exibição na cédula e na Mesa.
type AtribuicaoSnapshot struct {
	Ref   string   `json:"ref"`
	Itens []string `json:"itens"`
	Nota  string   `json:"nota,omitempty"`
}

// TokenValidationSnapshot acompanha o pedido VALIDAR_TOKEN (74B E2EE) no Delegado.
type TokenValidationSnapshot struct {
	Token    string `json:"token"`
	Pending  bool   `json:"pending"`
	Resolved bool   `json:"resolved"`
	Valid    bool   `json:"valid"`
	Message  string `json:"message"`
}

type pendingTokenCheck struct {
	token    string
	nonce    [8]byte
	resolved bool
	valid    bool
	status   uint8
}

func (p *pendingTokenCheck) snapshot() *TokenValidationSnapshot {
	msg := "Verificando token com a Mesa…"
	if p.resolved {
		if p.valid {
			msg = "Token confirmado pela Mesa."
		} else {
			msg = "Token não reconhecido pela Mesa. Confira o código do credenciamento."
		}
	}
	return &TokenValidationSnapshot{
		Token:    p.token,
		Pending:  !p.resolved,
		Resolved: p.resolved,
		Valid:    p.valid,
		Message:  msg,
	}
}

// Dispatch executa qualquer comando JSON da Fase 3 (gerenciamento de eleições,
// rol/credenciamento, escrutínios, desfazer, relatório, validação de token e
// consulta de atribuições do GTSI) por uma única porta C/JNI.
func (s *Session) Dispatch(rawJSON string) ActionResult {
	var req struct {
		Cmd        string  `json:"cmd"`
		DataDir    string  `json:"data_dir"`
		File       string  `json:"file"`
		Ambito     string  `json:"ambito"`
		Sociedade  string  `json:"sociedade"`
		Nome       string  `json:"nome"`
		Ano        int     `json:"ano"`
		LocalNome  string  `json:"local_nome"`
		Nato       bool    `json:"nato"`
		Nascimento string  `json:"nascimento"`
		ElectorID  int64   `json:"elector_id"`
		Presente   bool    `json:"presente"`
		PositionID int64   `json:"position_id"`
		Indicados  []int64 `json:"indicados"`
		Token      string  `json:"token"`
		SolicitacaoID int64 `json:"solicitacao_id"`
		AlertaID      int64 `json:"alerta_id"`
		Aberto        bool  `json:"aberto"`
		SolicitacaoSalva string `json:"solicitacao_salva"`
		Ref        string  `json:"ref"`
		Addr       string  `json:"addr"`
		Host       string  `json:"host"`
		// OffsetSegundos: deslocamento do fuso do aparelho em relação ao UTC.
		OffsetSegundos int `json:"offset_segundos"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &req); err != nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.errResultLocked(fmt.Sprintf("comando JSON inválido: %v", err))
	}

	switch req.Cmd {
	case "definir_fuso_horario":
		definirFusoHorario(req.OffsetSegundos)
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.okResultLocked(nil)
	case "list_elections":
		return s.ListElections(req.DataDir)
	case "create_election":
		return s.CreateElection(req.DataDir, req.Ambito, req.Sociedade, req.Nome, req.Ano)
	case "open_election":
		return s.OpenElection(req.DataDir, req.File)
	case "delete_election":
		return s.DeleteElection(req.DataDir, req.File)
	case "board_add_local":
		return s.BoardAddLocal(req.Nome)
	case "board_add_elector":
		return s.BoardAddElector(req.Nome, req.LocalNome, req.Nato, req.Nascimento)
	case "board_delete_elector":
		return s.BoardDeleteElector(req.ElectorID)
	case "board_credenciar":
		return s.BoardCredenciar(req.ElectorID)
	case "board_set_presente":
		return s.BoardSetPresente(req.ElectorID, req.Presente)
	case "board_reemitir_token":
		return s.BoardReemitirToken()
	case "board_declarar_abertura":
		return s.BoardDeclararAbertura()
	case "board_open_position":
		return s.BoardOpenPosition(req.PositionID, req.Indicados)
	case "board_close_round":
		return s.BoardCloseRound()
	case "board_undo_last":
		return s.BoardUndoLast()
	case "board_encerrar_eleicao":
		return s.BoardSetEleicaoEncerrada(true)
	case "board_reabrir_eleicao":
		return s.BoardSetEleicaoEncerrada(false)
	case "board_report":
		return s.BoardExportReport()
	case "voter_solicitar_acesso":
		return s.VoterSolicitarAcesso(uint32(req.ElectorID))
	case "voter_restaurar_solicitacao":
		return s.VoterRestaurarSolicitacao(req.SolicitacaoSalva)
	case "voter_consultar_solicitacao":
		return s.VoterConsultarSolicitacao()
	case "board_aprovar_solicitacao":
		return s.BoardAprovarSolicitacao(req.SolicitacaoID)
	case "voter_solicitar_acesso_fora_do_rol":
		return s.VoterSolicitarAcessoForaDoRol(req.Nome, req.LocalNome, req.Nascimento, req.Nato)
	case "board_aprovar_solicitacao_editada":
		return s.BoardAprovarSolicitacaoEditada(req.SolicitacaoID, req.Nome, req.LocalNome, req.Nascimento, req.Nato)
	case "board_recusar_solicitacao":
		return s.BoardRecusarSolicitacao(req.SolicitacaoID)
	case "board_definir_recebimento_solicitacoes":
		return s.BoardDefinirRecebimentoSolicitacoes(req.Aberto)
	case "board_dispensar_alerta_solicitacao":
		return s.BoardDispensarAlertaSolicitacao(req.AlertaID)
	case "voter_validate_token":
		return s.VoterValidateToken(req.Token)
	case "atribuicao_por_ref":
		return s.AtribuicaoPorRef(req.Ref)
	case "lan_start":
		return s.StartLAN(req.Addr, req.Host)
	case "lan_stop":
		return s.StopLAN()
	default:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.errResultLocked("comando desconhecido: " + req.Cmd)
	}
}

// ---------------------------------------------------------------------------
// Gerenciador de Eleições (ADR-0012)
// ---------------------------------------------------------------------------

// ListElections enumera todas as Eleições salvas em dataDir.
func (s *Session) ListElections(dataDir string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	mgr, err := store.OpenElections(dataDir)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	list, err := mgr.List(context.Background())
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	active := mgr.Active()
	items := make([]ElectionListItem, 0, len(list))
	for _, info := range list {
		if !info.Configurada {
			continue
		}
		items = append(items, ElectionListItem{
			File:        info.File,
			Nome:        info.Nome,
			Ambito:      info.Ambito,
			Sociedade:   info.Sociedade,
			Ano:         info.Ano,
			Aberta:      info.Aberta,
			Encerrada:   info.Encerrada,
			Votantes:    info.Votantes,
			Operacoes:   info.Operacoes,
			Ativa:       info.File == active,
			Configurada: info.Configurada,
		})
	}
	res := s.okResultLocked(nil)
	res.Elections = items
	return res
}

// CreateElection cria uma nova Eleição real em dataDir usando os presets do
// GTSI (Âmbito × Sociedade), persiste as chaves BLE no banco e inicia a Mesa.
func (s *Session) CreateElection(dataDir, ambito, sociedade, nome string, ano int) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(dataDir) == "" {
		return s.errResultLocked("pasta de dados obrigatória")
	}
	nome = strings.TrimSpace(nome)
	if nome == "" {
		return s.errResultLocked("informe o nome da entidade")
	}
	if ano <= 0 {
		ano = time.Now().Year()
	}
	if err := store.ValidateAmbitoSociedade(ambito, sociedade); err != nil {
		return s.errResultLocked(err.Error())
	}

	s.stopLocked()

	mgr, err := store.OpenElections(dataDir)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	file := mgr.NewFile()
	dbPath, err := mgr.Path(file)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return s.errResultLocked(err.Error())
	}

	ctx := context.Background()
	congID, err := st.SetupCongress(ctx, ambito, sociedade, nome, ano, nil)
	if err != nil {
		_ = st.Close()
		_ = mgr.Delete(file)
		return s.errResultLocked(err.Error())
	}
	if err := st.EnsureTokens(ctx, congID); err != nil {
		_ = st.Close()
		return s.errResultLocked(err.Error())
	}
	if err := mgr.SetActive(file); err != nil {
		_ = st.Close()
		return s.errResultLocked(err.Error())
	}

	return s.attachBoardStoreLocked(ctx, st, dataDir, file, congID)
}

// OpenElection abre uma Eleição existente em dataDir preservando suas chaves
// BLE (mesmo código de 4 dígitos e pareamento dos delegados em caso de reinício).
func (s *Session) OpenElection(dataDir, file string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.stopLocked()

	mgr, err := store.OpenElections(dataDir)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	if strings.TrimSpace(file) == "" {
		file = mgr.Active()
	}
	if file == "" {
		return s.errResultLocked("nenhuma eleição encontrada")
	}
	dbPath, err := mgr.Path(file)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	ctx := context.Background()
	cong, err := st.FirstCongress(ctx)
	if err != nil {
		_ = st.Close()
		return s.errResultLocked("eleição não configurada")
	}
	_ = mgr.SetActive(file)
	return s.attachBoardStoreLocked(ctx, st, dataDir, file, cong.ID)
}

// DeleteElection exclui permanentemente uma Eleição salva em disco.
func (s *Session) DeleteElection(dataDir, file string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	if file == s.activeFile && s.role == RoleBoard {
		s.stopLocked()
	}
	mgr, err := store.OpenElections(dataDir)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	if err := mgr.Delete(file); err != nil {
		return s.errResultLocked(err.Error())
	}
	s.logLocked("Eleição excluída: %s", file)
	return s.okResultLocked(nil)
}

func (s *Session) attachBoardStoreLocked(ctx context.Context, st *store.Store, dataDir, file string, congID int64) ActionResult {
	keys, err := loadOrCreateBoardKeys(ctx, st)
	if err != nil {
		_ = st.Close()
		return s.errResultLocked(fmt.Sprintf("falha nas chaves BLE: %v", err))
	}
	engine, err := bleproto.NewBoardEngineForStore(st, keys, func() {
		s.broadcastWebIfRunning()
	})
	if err != nil {
		_ = st.Close()
		return s.errResultLocked(err.Error())
	}
	if err := engine.SyncFromStore(ctx); err != nil {
		_ = st.Close()
		return s.errResultLocked(err.Error())
	}

	positions, _ := st.Positions(ctx, congID)
	posIDs := make([]int64, 0, len(positions))
	for _, p := range positions {
		posIDs = append(posIDs, p.ID)
	}

	s.role = RoleBoard
	s.st = st
	s.dataDir = dataDir
	s.activeFile = file
	s.congID = congID
	s.posIDs = posIDs
	s.activePos = 0
	s.board = engine
	s.boardDedupe = bleproto.NewDedupeCache(bleproto.DefaultDedupeSize, bleproto.DefaultDedupeTTL)
	s.spikeTokens = nil
	s.stats = StatsSnapshot{}

	s.logLocked("Eleição aberta (%s): código %s · %d cargos",
		file, bleproto.FormatSAS(keys.SAS), len(posIDs))
	return s.okResultLocked(nil)
}

func loadOrCreateBoardKeys(ctx context.Context, st *store.Store) (*bleproto.BoardKeys, error) {
	signHex, _ := st.GetSetting(ctx, settingBLESignSeed)
	encHex, _ := st.GetSetting(ctx, settingBLEEncSeed)
	if len(signHex) == 64 && len(encHex) == 64 {
		ss, err1 := decodeHex32(signHex)
		es, err2 := decodeHex32(encHex)
		if err1 == nil && err2 == nil {
			return bleproto.BoardKeysFromSeeds(ss, es)
		}
	}
	var ss, es [32]byte
	if _, err := io.ReadFull(rand.Reader, ss[:]); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rand.Reader, es[:]); err != nil {
		return nil, err
	}
	if err := st.SetSetting(ctx, settingBLESignSeed, hex.EncodeToString(ss[:])); err != nil {
		return nil, err
	}
	if err := st.SetSetting(ctx, settingBLEEncSeed, hex.EncodeToString(es[:])); err != nil {
		return nil, err
	}
	return bleproto.BoardKeysFromSeeds(ss, es)
}

// ---------------------------------------------------------------------------
// Operações reais da Mesa (Rol, Credenciamento, Abertura, Escrutínios, Ata)
// ---------------------------------------------------------------------------

func (s *Session) BoardAddLocal(nome string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	nome = strings.TrimSpace(nome)
	if nome == "" {
		return s.errResultLocked("informe o nome da unidade")
	}
	if _, err := s.st.AddLocal(context.Background(), s.congID, nome, 0); err != nil {
		return s.errResultLocked(err.Error())
	}
	s.logLocked("Unidade cadastrada: %s", nome)
	return s.okResultLocked(nil)
}

func (s *Session) BoardAddElector(nome, localNome string, nato bool, nascimento string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	nome = strings.TrimSpace(nome)
	if nome == "" {
		return s.errResultLocked("informe o nome")
	}
	ctx := context.Background()
	var localID *int64
	ln := strings.TrimSpace(localNome)
	if !nato && ln != "" {
		id, err := s.st.LocalByNameOrCreate(ctx, s.congID, ln, 0)
		if err != nil {
			return s.errResultLocked(err.Error())
		}
		localID = &id
	}
	if _, err := s.st.AddElector(ctx, s.congID, nome, localID, nil, nato, strings.TrimSpace(nascimento)); err != nil {
		return s.errResultLocked(err.Error())
	}
	_ = s.st.EnsureTokens(ctx, s.congID)
	// Difunde o rol atualizado (nomes que podem pedir acesso).
	return s.syncBoardAndBroadcastLocked("Cadastrado no rol: " + nome)
}

func (s *Session) BoardDeleteElector(electorID int64) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	if err := s.st.DeleteElector(context.Background(), electorID); err != nil {
		return s.errResultLocked(err.Error())
	}
	return s.syncBoardAndBroadcastLocked("Removido do rol")
}

func (s *Session) BoardCredenciar(electorID int64) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	ctx := context.Background()
	if err := s.st.EnsureTokens(ctx, s.congID); err != nil {
		return s.errResultLocked(err.Error())
	}
	tok, err := s.st.Credenciar(ctx, s.congID, electorID)
	if errors.Is(err, store.ErrCredenciadoPorSolicitacao) {
		return s.conflitoSolicitacaoLocked(electorID, err)
	}
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	res := s.syncBoardAndBroadcastLocked("Presença registrada e token entregue")
	res.IssuedToken = tok
	return res
}

func (s *Session) BoardSetPresente(electorID int64, presente bool) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	if err := s.st.SetPresente(context.Background(), electorID, presente); err != nil {
		return s.errResultLocked(err.Error())
	}
	return s.syncBoardAndBroadcastLocked("Presença atualizada")
}

func (s *Session) BoardReemitirToken() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	ctx := context.Background()
	if err := s.st.EnsureTokens(ctx, s.congID); err != nil {
		return s.errResultLocked(err.Error())
	}
	tok, err := s.st.IssueToken(ctx, s.congID)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	s.logLocked("Token reemitido (ADR-0002)")
	res := s.okResultLocked(nil)
	res.IssuedToken = tok
	return res
}

func (s *Session) BoardDeclararAbertura() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	if err := s.st.DeclararAbertura(context.Background(), s.congID); err != nil {
		return s.errResultLocked(err.Error())
	}
	return s.syncBoardAndBroadcastLocked("Abertura declarada")
}

func (s *Session) BoardOpenPosition(positionID int64, indicados []int64) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	ctx := context.Background()
	rounds, err := s.st.Rounds(ctx, positionID)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	var r store.Round
	if len(rounds) == 0 {
		r, err = s.st.AbrirCargo(ctx, s.congID, positionID, indicados)
	} else {
		r, err = s.st.AbrirProximoEscrutinio(ctx, positionID)
	}
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	return s.syncBoardAndBroadcastLocked(fmt.Sprintf("Escrutínio #%d aberto", r.Numero))
}

func (s *Session) BoardUndoLast() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	if err := s.st.UndoLast(context.Background()); err != nil {
		return s.errResultLocked(err.Error())
	}
	return s.syncBoardAndBroadcastLocked("Última operação desfeita (ADR-0006)")
}

func (s *Session) BoardSetEleicaoEncerrada(encerrar bool) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	ctx := context.Background()
	var err error
	if encerrar {
		err = s.st.EncerrarEleicao(ctx, s.congID)
	} else {
		err = s.st.ReabrirEleicao(ctx, s.congID)
	}
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	msg := "Eleição encerrada"
	if !encerrar {
		msg = "Eleição reaberta"
	}
	return s.syncBoardAndBroadcastLocked(msg)
}

func (s *Session) syncBoardAndBroadcastLocked(logMsg string) ActionResult {
	if err := s.board.SyncFromStore(context.Background()); err != nil {
		return s.errResultLocked(err.Error())
	}
	var bcast [][]byte
	if an := s.board.AnuncioPacket(); len(an) > 0 {
		bcast = append(bcast, an)
	}
	if ced := s.board.CedulaPacket(); len(ced) > 0 {
		bcast = append(bcast, ced)
	}
	if res := s.board.ResultadoPacket(); len(res) > 0 {
		bcast = append(bcast, res)
	}
	if v := s.board.RolVer(); v != s.rolVerEnviado {
		s.rolVerEnviado = v
		bcast = append(bcast, s.board.RolPacket())
	}
	respostas, err := s.board.AtualizarSolicitacoes(context.Background())
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	bcast = append(bcast, respostas...)
	out := s.broadcastLocked(bcast, "")
	s.broadcastWebIfRunningLocked()
	s.logLocked("%s · difundido para %d par(es)", logMsg, len(out))
	return s.okResultLocked(out)
}

// BoardExportReport gera o texto completo da Ata / Relatório de Apuração da
// Eleição atual para compartilhamento (WhatsApp, PDF, e-mail, impressão).
func (s *Session) BoardExportReport() ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleBoard || s.st == nil {
		return s.errResultLocked("sessão não está no modo Mesa")
	}
	ctx := context.Background()
	cong, err := s.st.FirstCongress(ctx)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	q, err := s.st.Quorum(ctx, cong.ID)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	positions, err := s.st.Positions(ctx, cong.ID)
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	termos := terminologiaPara(cong.Ambito, cong.Sociedade)

	var b strings.Builder
	fmt.Fprintf(&b, "ATA DE APURAÇÃO — %s (%d)\n", cong.Nome, cong.Ano)
	fmt.Fprintf(&b, "%s · %s · Âmbito: %s\n", termos.Evento, cong.Sociedade, cong.Ambito)
	fmt.Fprintf(&b, "Presentes: %d | Credenciados: %d | Rol: %d\n", q.Presentes, q.Credenciados, q.RolTotal)
	if termos.UsaUnidades {
		fmt.Fprintf(&b, "%ss representadas: %d / %d\n", termos.Unidade, q.UnidadesRepr, q.UnidadesTotal)
	}
	b.WriteString("\nDIRETORIA ELEITA\n")
	for _, p := range positions {
		eleito := "(pendente)"
		if p.EleitoNome != "" {
			eleito = p.EleitoNome
		}
		fmt.Fprintf(&b, "- %s: %s\n", p.Nome, eleito)
	}

	b.WriteString("\nESCRUTÍNIOS APURADOS\n")
	for _, p := range positions {
		rounds, _ := s.st.Rounds(ctx, p.ID)
		for _, r := range rounds {
			if r.Status != "encerrado" {
				continue
			}
			t, err := s.st.Tally(ctx, r.ID)
			if err != nil {
				continue
			}
			fmt.Fprintf(&b, "\n%s — %dº escrutínio (Depositados: %d · Maioria: %d · Brancos: %d · Nulos: %d · Abstenções: %d)\n",
				p.Nome, r.Numero, t.Depositados, t.Maioria, t.Brancos, t.Nulos, t.Abstencoes)
			for _, l := range t.Lines {
				tag := ""
				if t.Eleito != nil && t.Eleito.ElectorID == l.ElectorID {
					tag = " [ELEITO]"
				}
				fmt.Fprintf(&b, "  • %s: %d voto(s)%s\n", l.Nome, l.Votos, tag)
			}
		}
	}

	res := s.okResultLocked(nil)
	res.ReportText = b.String()
	return res
}

// ---------------------------------------------------------------------------
// Delegado: Validação antecipada de Token (VALIDAR_TOKEN) + Atribuições GTSI
// ---------------------------------------------------------------------------

// VoterValidateToken cifra VALIDAR_TOKEN (74B E2EE) e envia pela malha para
// confirmar se o token digitado foi entregue no Credenciamento.
func (s *Session) VoterValidateToken(token string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.role != RoleVoter || s.relay == nil {
		return s.errResultLocked("conecte-se primeiro a uma eleição")
	}
	tok := strings.ToUpper(strings.TrimSpace(token))
	if len(tok) != 4 {
		return s.errResultLocked("o token deve ter 4 caracteres")
	}
	var nonce [8]byte
	if _, err := io.ReadFull(rand.Reader, nonce[:]); err != nil {
		return s.errResultLocked(err.Error())
	}
	pkt, err := bleproto.SealValidarToken(s.relay.ElectionID, s.relay.EncPub, bleproto.ValidarTokenPayload{
		Token:        tok,
		ReceiptNonce: nonce,
	})
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	raw, err := pkt.Encode()
	if err != nil {
		return s.errResultLocked(err.Error())
	}
	s.relay.Dedupe.SeenOrAdd(pkt.Header.PacketID)
	s.tokenCheck = &pendingTokenCheck{
		token: tok,
		nonce: nonce,
	}
	out := s.broadcastLocked([][]byte{raw}, "")
	s.logLocked("VALIDAR_TOKEN cifrado (%dB) enviado para %d par(es)", len(raw), len(out))
	return s.okResultLocked(out)
}

func (s *Session) checkPendingTokenValidationLocked() {
	if s.tokenCheck == nil || s.tokenCheck.resolved || s.relay == nil {
		return
	}
	st, found := s.relay.LookupRecibo(0, s.tokenCheck.nonce)
	if !found {
		return
	}
	s.tokenCheck.resolved = true
	s.tokenCheck.status = st
	s.tokenCheck.valid = st == bleproto.ReceiptAceito
	s.logLocked("Validação de token recebida: %s", receiptStatusLabel(st))
}

func (s *Session) recordResultadoHistoryLocked() {
	if s.relay == nil {
		return
	}
	res, ok := s.relay.ResultadoAtual()
	if !ok || res.RoundID == 0 {
		return
	}
	snap := *toResultadoSnapshot(res)
	for i := range s.resultadosHist {
		if s.resultadosHist[i].RoundID == snap.RoundID {
			s.resultadosHist[i] = snap
			return
		}
	}
	s.resultadosHist = append(s.resultadosHist, snap)
}

// AtribuicaoPorRef devolve o texto do GTSI correspondente à referência da cédula.
func (s *Session) AtribuicaoPorRef(ref string) ActionResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := store.AtribuicaoPorRef(ref)
	if !ok {
		return s.errResultLocked("atribuição não encontrada para: " + ref)
	}
	res := s.okResultLocked(nil)
	res.Atribuicao = &AtribuicaoSnapshot{
		Ref:   at.Ref,
		Itens: append([]string(nil), at.Itens...),
		Nota:  at.Nota,
	}
	return res
}

// ---------------------------------------------------------------------------
// Projeção completa da Mesa para StateSnapshot.Board
// ---------------------------------------------------------------------------

func (s *Session) buildBoardManagementLocked() *BoardManagementSnapshot {
	if s.role != RoleBoard || s.st == nil {
		return nil
	}
	ctx := context.Background()
	cong, err := s.st.FirstCongress(ctx)
	if err != nil {
		return nil
	}
	q, err := s.st.Quorum(ctx, cong.ID)
	if err != nil {
		return nil
	}
	locals, _ := s.st.Locals(ctx, cong.ID)
	electors, _ := s.st.Electors(ctx, cong.ID)
	positions, _ := s.st.Positions(ctx, cong.ID)
	_, _, hasOpen, _ := s.st.OpenRound(ctx, cong.ID)
	lastOp, hasLastOp, _ := s.st.LastOperation(ctx)

	locSnaps := make([]LocalSnapshot, 0, len(locals))
	for _, l := range locals {
		locSnaps = append(locSnaps, LocalSnapshot{ID: l.ID, Nome: l.Nome})
	}
	elSnaps := make([]ElectorSnapshot, 0, len(electors))
	for _, e := range electors {
		elSnaps = append(elSnaps, ElectorSnapshot{
			ID:          e.ID,
			Nome:        e.Nome,
			LocalNome:   e.LocalNome,
			Nato:        e.Nato,
			Nascimento:  e.Nascimento.String,
			Credenciado: e.Credenciado,
			Presente:    e.Presente,
			CredenciadoPorSolicitacaoEm: e.CredenciadoPorSolicitacaoEm,
		})
	}
	posSnaps := make([]PositionSnapshot, 0, len(positions))
	for _, p := range positions {
		rounds, _ := s.st.Rounds(ctx, p.ID)
		lastNum := 0
		if len(rounds) > 0 {
			lastNum = rounds[len(rounds)-1].Numero
		}
		atribRef := ""
		if at, ok := store.AtribuicoesCargo(cong.Ambito, cong.Sociedade, p.Role); ok {
			atribRef = at.Ref
		}
		podeAbrir := cong.AberturaDeclarada && !cong.Encerrada && !hasOpen && p.Status == "pendente" && len(rounds) == 0
		podeProx := cong.AberturaDeclarada && !cong.Encerrada && !hasOpen && p.Status != "decidido" && len(rounds) > 0 && lastNum < store.MaxRounds
		posSnaps = append(posSnaps, PositionSnapshot{
			ID:               p.ID,
			Nome:             p.Nome,
			Role:             p.Role,
			Seq:              p.Seq,
			Status:           p.Status,
			EleitoNome:       p.EleitoNome,
			UltimoEscrutinio: lastNum,
			PodeAbrir:        podeAbrir,
			PodeProximoTurno: podeProx,
			AtribuicaoRef:    atribRef,
		})
	}

	return &BoardManagementSnapshot{
		Congress: CongressSnapshot{
			ID:                cong.ID,
			Arquivo:           s.activeFile,
			Ambito:            cong.Ambito,
			Sociedade:         cong.Sociedade,
			Nome:              cong.Nome,
			Ano:               cong.Ano,
			AberturaDeclarada: cong.AberturaDeclarada,
			Encerrada:         cong.Encerrada,
		},
		Termos: terminologiaPara(cong.Ambito, cong.Sociedade),
		Quorum: QuorumSnapshot{
			Ambito:          q.Ambito,
			Ok:              q.Ok,
			Presentes:       q.Presentes,
			Credenciados:    q.Credenciados,
			RolTotal:        q.RolTotal,
			UnidadesTotal:   q.UnidadesTotal,
			UnidadesRepr:    q.UnidadesRepr,
			Elegiveis:       q.Elegiveis,
			CargosAtivos:    q.CargosAtivos,
			ElegiveisOk:     q.ElegiveisOk,
			TokensEntregues: q.TokensEntregues,
			Reemissoes:      q.Reemissoes,
		},
		Locals:     locSnaps,
		Electors:   elSnaps,
		Positions:  posSnaps,
		HasOpenRnd: hasOpen,
		CanUndo:    hasLastOp,
		LastOpDesc: lastOp.Descricao,
		Solicitacoes:        s.solicitacoesFilaLocked(cong.ID),
		SolicitacoesAbertas: s.solicitacoesAbertasLocked(),
		AlertasSolicitacao:  s.alertasSolicitacaoLocked(cong.ID),
		ResumoSolicitacoes:  s.resumoSolicitacoesLocked(cong.ID),
	}
}

func terminologiaPara(ambito, sociedade string) TerminologiaSnapshot {
	switch ambito {
	case store.AmbitoLocal:
		return TerminologiaSnapshot{
			Evento:         "Plenária",
			Votante:        "Sócio Ativo",
			Votantes:       "Sócios Ativos",
			Credenciamento: "Chamada",
			Unidade:        "",
			UsaUnidades:    false,
		}
	case store.AmbitoSinodal:
		return TerminologiaSnapshot{
			Evento:         "Congresso",
			Votante:        "Delegado",
			Votantes:       "Delegados",
			Credenciamento: "Credenciamento",
			Unidade:        "Federação",
			UsaUnidades:    true,
		}
	case store.AmbitoNacional:
		return TerminologiaSnapshot{
			Evento:         "Congresso",
			Votante:        "Delegado",
			Votantes:       "Delegados",
			Credenciamento: "Credenciamento",
			Unidade:        "Confederação Sinodal",
			UsaUnidades:    true,
		}
	default:
		un := sociedade + " Local"
		if sociedade == "" {
			un = "Sociedade Local"
		}
		return TerminologiaSnapshot{
			Evento:         "Congresso",
			Votante:        "Delegado",
			Votantes:       "Delegados",
			Credenciamento: "Credenciamento",
			Unidade:        un,
			UsaUnidades:    true,
		}
	}
}

// definirFusoHorario põe a hora local do motor no fuso do aparelho. O Go no
// Android não acha o fuso sozinho (fica em UTC), e os horários mostrados à Mesa
// (fila, alertas, "credenciado por Solicitação às HH:MM") saem em hora local.
// O app chama uma vez ao iniciar, antes de abrir a Sessão.
func definirFusoHorario(offsetSegundos int) {
	time.Local = time.FixedZone("local", offsetSegundos)
}
