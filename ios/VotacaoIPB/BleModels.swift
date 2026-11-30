import Foundation

struct OutboundPeer: Codable, Sendable {
    let peerID: String
    let frames: [String]

    enum CodingKeys: String, CodingKey {
        case peerID = "peer_id"
        case frames
    }
}

struct ElectionListItem: Codable, Identifiable, Sendable {
    let file: String
    let nome: String
    let ambito: String
    let sociedade: String
    let ano: Int
    let aberta: Bool
    let encerrada: Bool
    let votantes: Int
    let operacoes: Int
    let ativa: Bool
    let configurada: Bool

    var id: String { file }
}

struct TerminologiaSnapshot: Codable, Sendable {
    let evento: String
    let votante: String
    let votantes: String
    let credenciamento: String
    let unidade: String
    let usaUnidades: Bool

    enum CodingKeys: String, CodingKey {
        case evento, votante, votantes, credenciamento, unidade
        case usaUnidades = "usa_unidades"
    }
}

struct CongressSnapshot: Codable, Sendable {
    let id: Int64
    let arquivo: String
    let ambito: String
    let sociedade: String
    let nome: String
    let ano: Int
    let aberturaDeclarada: Bool
    let encerrada: Bool

    enum CodingKeys: String, CodingKey {
        case id, arquivo, ambito, sociedade, nome, ano, encerrada
        case aberturaDeclarada = "abertura_declarada"
    }
}

struct QuorumSnapshot: Codable, Sendable {
    let ambito: String
    let ok: Bool
    let presentes: Int
    let credenciados: Int
    let rolTotal: Int
    let unidadesTotal: Int
    let unidadesRepr: Int
    let elegiveis: Int
    let cargosAtivos: Int
    let elegiveisOk: Bool
    let tokensEntregues: Int
    let reemissoes: Int

    enum CodingKeys: String, CodingKey {
        case ambito, ok, presentes, credenciados, elegiveis, reemissoes
        case rolTotal = "rol_total"
        case unidadesTotal = "unidades_total"
        case unidadesRepr = "unidades_repr"
        case cargosAtivos = "cargos_ativos"
        case elegiveisOk = "elegiveis_ok"
        case tokensEntregues = "tokens_entregues"
    }
}

struct LocalSnapshot: Codable, Identifiable, Sendable {
    let id: Int64
    let nome: String
}

struct ElectorSnapshot: Codable, Identifiable, Sendable {
    let id: Int64
    let nome: String
    let localNome: String
    let nato: Bool
    let nascimento: String
    let credenciado: Bool
    let presente: Bool
    /// "HH:MM" quando entrou por Solicitação de acesso aprovada (ADR-0017).
    let credenciadoPorSolicitacaoEm: String?

    enum CodingKeys: String, CodingKey {
        case id, nome, nato, nascimento, credenciado, presente
        case localNome = "local_nome"
        case credenciadoPorSolicitacaoEm = "credenciado_por_solicitacao_em"
    }
}

/// Linha da fila única de Solicitações de acesso (BLE + Rede local).
struct SolicitacaoFilaSnapshot: Codable, Identifiable, Sendable {
    let id: Int64
    let electorID: Int64
    let nome: String
    let localNome: String
    let nascimento: String
    let nato: Bool
    let noRol: Bool
    let criadoEm: String

    enum CodingKeys: String, CodingKey {
        case id, nome, nascimento, nato
        case electorID = "elector_id"
        case localNome = "local_nome"
        case noRol = "no_rol"
        case criadoEm = "criado_em"
    }
}

/// Tentativa barrada por já existir Solicitação ou credenciamento do mesmo nome.
struct AlertaSolicitacaoSnapshot: Codable, Identifiable, Sendable {
    let id: Int64
    let electorID: Int64
    let nome: String
    let localNome: String
    let criadoEm: String

    enum CodingKeys: String, CodingKey {
        case id, nome
        case electorID = "elector_id"
        case localNome = "local_nome"
        case criadoEm = "criado_em"
    }
}

struct ResumoSolicitacoesSnapshot: Codable, Sendable {
    let credenciados: Int
    let recusadas: Int
    let pendentes: Int

    static let vazio = ResumoSolicitacoesSnapshot(credenciados: 0, recusadas: 0, pendentes: 0)
}

/// A pessoa real chegou à Mesa e o nome já entrou por Solicitação: o remédio é reemitir o Token.
struct ConflitoSolicitacaoSnapshot: Codable, Sendable {
    let electorID: Int64
    let nome: String
    let localNome: String
    let credenciadoPorSolicitacaoEm: String
    let mensagem: String

    enum CodingKeys: String, CodingKey {
        case nome, mensagem
        case electorID = "elector_id"
        case localNome = "local_nome"
        case credenciadoPorSolicitacaoEm = "credenciado_por_solicitacao_em"
    }
}

/// Solicitação de acesso feita por este aparelho (votante BLE).
struct SolicitacaoSnapshot: Codable, Sendable {
    let electorID: UInt32
    let nome: String
    let foraDoRol: Bool
    let status: String
    let token: String?
    let attempts: Int
    /// Pedido em andamento para guardar e restaurar ao reabrir o app (vazio quando decidido).
    var salva: String? = nil

    enum CodingKeys: String, CodingKey {
        case nome, status, token, attempts, salva
        case electorID = "elector_id"
        case foraDoRol = "fora_do_rol"
    }
}

struct PositionSnapshot: Codable, Identifiable, Sendable {
    let id: Int64
    let nome: String
    let role: String
    let seq: Int
    let status: String
    let eleitoNome: String
    let ultimoEscrutinio: Int
    let podeAbrir: Bool
    let podeProximoTurno: Bool
    let atribuicaoRef: String

    enum CodingKeys: String, CodingKey {
        case id, nome, role, seq, status
        case eleitoNome = "eleito_nome"
        case ultimoEscrutinio = "ultimo_escrutinio"
        case podeAbrir = "pode_abrir"
        case podeProximoTurno = "pode_proximo_turno"
        case atribuicaoRef = "atribuicao_ref"
    }
}

struct BoardManagementSnapshot: Codable, Sendable {
    let congress: CongressSnapshot
    let termos: TerminologiaSnapshot
    let quorum: QuorumSnapshot
    let locals: [LocalSnapshot]
    let electors: [ElectorSnapshot]
    let positions: [PositionSnapshot]
    let hasOpenRound: Bool
    let canUndo: Bool
    let lastOpDesc: String
    private let solicitacoesRaw: [SolicitacaoFilaSnapshot]?
    let solicitacoesAbertas: Bool
    private let alertasSolicitacaoRaw: [AlertaSolicitacaoSnapshot]?
    private let resumoSolicitacoesRaw: ResumoSolicitacoesSnapshot?

    var solicitacoes: [SolicitacaoFilaSnapshot] { solicitacoesRaw ?? [] }
    var alertasSolicitacao: [AlertaSolicitacaoSnapshot] { alertasSolicitacaoRaw ?? [] }
    var resumoSolicitacoes: ResumoSolicitacoesSnapshot { resumoSolicitacoesRaw ?? .vazio }

    enum CodingKeys: String, CodingKey {
        case congress, termos, quorum, locals, electors, positions
        case hasOpenRound = "has_open_round"
        case canUndo = "can_undo"
        case lastOpDesc = "last_op_desc"
        case solicitacoesRaw = "solicitacoes"
        case solicitacoesAbertas = "solicitacoes_abertas"
        case alertasSolicitacaoRaw = "alertas_solicitacao"
        case resumoSolicitacoesRaw = "resumo_solicitacoes"
    }
}

struct AtribuicaoSnapshot: Codable, Sendable {
    let ref: String
    let itens: [String]
    let nota: String?
}

struct TokenValidationSnapshot: Codable, Sendable {
    let token: String
    let pending: Bool
    let resolved: Bool
    let valid: Bool
    let message: String
}

struct ActionResult: Codable, Sendable {
    let ok: Bool
    let error: String?
    let qrVote: String?
    let issuedToken: String?
    let reportText: String?
    let elections: [ElectionListItem]?
    let atribuicao: AtribuicaoSnapshot?
    var conflito: ConflitoSolicitacaoSnapshot? = nil
    let send: [OutboundPeer]?
    let state: StateSnapshot

    enum CodingKeys: String, CodingKey {
        case ok, error, send, state, elections, atribuicao, conflito
        case qrVote = "qr_vote"
        case issuedToken = "issued_token"
        case reportText = "report_text"
    }
}

struct SpikeTokenInfo: Codable, Identifiable, Sendable {
    let electorID: UInt32
    let nome: String
    let token: String

    var id: UInt32 { electorID }

    enum CodingKeys: String, CodingKey {
        case electorID = "elector_id"
        case nome, token
    }
}

struct PeerSnapshot: Codable, Identifiable, Sendable {
    let peerID: String
    let mtu: Int
    let framesRX: UInt64
    let framesTX: UInt64

    var id: String { peerID }

    enum CodingKeys: String, CodingKey {
        case peerID = "peer_id"
        case mtu
        case framesRX = "frames_rx"
        case framesTX = "frames_tx"
    }
}

struct PendingPairing: Codable, Sendable {
    let electionID: String
    let sas: String
    let entidadeNome: String
    let pairingURI: String

    enum CodingKeys: String, CodingKey {
        case electionID = "election_id"
        case sas
        case entidadeNome = "entidade_nome"
        case pairingURI = "pairing_uri"
    }
}

struct AnuncioSnapshot: Codable, Sendable {
    let stateVer: UInt32
    let electionStatus: UInt8
    let statusLabel: String
    let aberturaDeclarada: Bool
    let roundID: UInt32
    let escrutinioNum: UInt8
    let votaramCount: UInt16
    let presentesCount: UInt16
    let receiptsVer: UInt32
    let resultVer: UInt32
    let entidadeNome: String
    let cargoNome: String
    var solicitacoesAbertas: Bool? = nil
    var foraDoRolPedeUnidade: Bool? = nil

    enum CodingKeys: String, CodingKey {
        case solicitacoesAbertas = "solicitacoes_abertas"
        case foraDoRolPedeUnidade = "fora_do_rol_pede_unidade"
        case stateVer = "state_ver"
        case electionStatus = "election_status"
        case statusLabel = "status_label"
        case aberturaDeclarada = "abertura_declarada"
        case roundID = "round_id"
        case escrutinioNum = "escrutinio_num"
        case votaramCount = "votaram_count"
        case presentesCount = "presentes_count"
        case receiptsVer = "receipts_ver"
        case resultVer = "result_ver"
        case entidadeNome = "entidade_nome"
        case cargoNome = "cargo_nome"
    }
}

struct VotavelSnapshot: Codable, Identifiable, Hashable, Sendable {
    let electorID: UInt32
    let nome: String
    let unidade: String

    var id: UInt32 { electorID }

    enum CodingKeys: String, CodingKey {
        case electorID = "elector_id"
        case nome, unidade
    }
}

struct CedulaSnapshot: Codable, Sendable {
    let roundID: UInt32
    let cargoNome: String
    let atribuicaoRef: String
    let restrito: Bool
    let votaveis: [VotavelSnapshot]

    enum CodingKeys: String, CodingKey {
        case roundID = "round_id"
        case cargoNome = "cargo_nome"
        case atribuicaoRef = "atribuicao_ref"
        case restrito, votaveis
    }
}

struct ResultadoLinhaSnapshot: Codable, Identifiable, Sendable {
    let electorID: UInt32
    let nome: String
    let unidade: String
    let votos: UInt16

    var id: UInt32 { electorID }

    enum CodingKeys: String, CodingKey {
        case electorID = "elector_id"
        case nome, unidade, votos
    }
}

struct ResultadoSnapshot: Codable, Identifiable, Sendable {
    let roundID: UInt32
    let resultVer: UInt32
    let cargoNome: String
    let escrutinioNum: UInt8
    let presentes: UInt16
    let depositados: UInt16
    let limiar: UInt16
    let brancos: UInt16
    let nulos: UInt16
    let abstencoes: UInt16
    let eleitoID: UInt32
    let desempateIdade: Bool
    let linhas: [ResultadoLinhaSnapshot]

    var id: UInt32 { roundID }

    enum CodingKeys: String, CodingKey {
        case roundID = "round_id"
        case resultVer = "result_ver"
        case cargoNome = "cargo_nome"
        case escrutinioNum = "escrutinio_num"
        case presentes, depositados, limiar, brancos, nulos, abstencoes
        case eleitoID = "eleito_id"
        case desempateIdade = "desempate_idade"
        case linhas
    }
}

struct VoteTrackerSnapshot: Codable, Sendable {
    let roundID: UInt32
    let receiptID: String
    let pending: Bool
    let attempts: Int
    let statusCode: Int
    let statusText: String
    let latencyMS: Int64
    let qrVote: String

    enum CodingKeys: String, CodingKey {
        case roundID = "round_id"
        case receiptID = "receipt_id"
        case pending, attempts
        case statusCode = "status_code"
        case statusText = "status_text"
        case latencyMS = "latency_ms"
        case qrVote = "qr_vote"
    }
}

struct StatsSnapshot: Codable, Sendable {
    let packetsRX: UInt64
    let packetsTX: UInt64
    let packetsRelayed: UInt64
    let framesRX: UInt64
    let framesTX: UInt64
    let errors: UInt64
    let hasRoundSecrets: Bool

    enum CodingKeys: String, CodingKey {
        case packetsRX = "packets_rx"
        case packetsTX = "packets_tx"
        case packetsRelayed = "packets_relayed"
        case framesRX = "frames_rx"
        case framesTX = "frames_tx"
        case errors
        case hasRoundSecrets = "has_round_secrets"
    }
}

struct LanSnapshot: Codable, Sendable {
    let running: Bool
    let url: String
    let screenURL: String
    let boardURL: String
    let pin: String
    let port: Int
    let host: String

    enum CodingKeys: String, CodingKey {
        case running, url, pin, port, host
        case screenURL = "screen_url"
        case boardURL = "board_url"
    }
}

struct StateSnapshot: Codable, Sendable {
    let role: String
    let serviceUUID: String
    let charTXUUID: String
    let charRXUUID: String
    let electionID: String?
    let sas: String?
    let localName: String?
    let pairingURI: String?
    let paired: Bool
    let pendingPairing: PendingPairing?
    let spikeTokens: [SpikeTokenInfo]?
    let board: BoardManagementSnapshot?
    let lan: LanSnapshot?
    let anuncio: AnuncioSnapshot?
    let cedula: CedulaSnapshot?
    let resultado: ResultadoSnapshot?
    let resultadosHistorico: [ResultadoSnapshot]?
    let voteTracker: VoteTrackerSnapshot?
    let tokenValidation: TokenValidationSnapshot?
    var rol: [VotavelSnapshot]? = nil
    var solicitacao: SolicitacaoSnapshot? = nil
    let peers: [PeerSnapshot]
    let stats: StatsSnapshot
    let logs: [String]

    enum CodingKeys: String, CodingKey {
        case role, board, lan
        case serviceUUID = "service_uuid"
        case charTXUUID = "char_tx_uuid"
        case charRXUUID = "char_rx_uuid"
        case electionID = "election_id"
        case sas
        case localName = "local_name"
        case pairingURI = "pairing_uri"
        case paired
        case pendingPairing = "pending_pairing"
        case spikeTokens = "spike_tokens"
        case anuncio, cedula, resultado
        case resultadosHistorico = "resultados_historico"
        case voteTracker = "vote_tracker"
        case tokenValidation = "token_validation"
        case rol, solicitacao
        case peers, stats, logs
    }

    static let idle = StateSnapshot(
        role: "idle",
        serviceUUID: "1B0B0001-766F-7461-6361-6F2D69706231",
        charTXUUID: "1B0B0002-766F-7461-6361-6F2D69706231",
        charRXUUID: "1B0B0003-766F-7461-6361-6F2D69706231",
        electionID: nil,
        sas: nil,
        localName: nil,
        pairingURI: nil,
        paired: false,
        pendingPairing: nil,
        spikeTokens: nil,
        board: nil,
        lan: nil,
        anuncio: nil,
        cedula: nil,
        resultado: nil,
        resultadosHistorico: nil,
        voteTracker: nil,
        tokenValidation: nil,
        peers: [],
        stats: StatsSnapshot(
            packetsRX: 0, packetsTX: 0, packetsRelayed: 0,
            framesRX: 0, framesTX: 0, errors: 0, hasRoundSecrets: false
        ),
        logs: []
    )
}

struct VectorCheckResult: Codable, Sendable {
    let ok: Bool
    let error: String?
    let checks: [String]?
}
