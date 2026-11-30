import Foundation

struct OutboundPeer: Codable, Sendable {
    let peerID: String
    let frames: [String]

    enum CodingKeys: String, CodingKey {
        case peerID = "peer_id"
        case frames
    }
}

struct ActionResult: Codable, Sendable {
    let ok: Bool
    let error: String?
    let qrVote: String?
    let send: [OutboundPeer]?
    let state: StateSnapshot

    enum CodingKeys: String, CodingKey {
        case ok, error, send, state
        case qrVote = "qr_vote"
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

    enum CodingKeys: String, CodingKey {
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

struct ResultadoSnapshot: Codable, Sendable {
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
    let anuncio: AnuncioSnapshot?
    let cedula: CedulaSnapshot?
    let resultado: ResultadoSnapshot?
    let voteTracker: VoteTrackerSnapshot?
    let peers: [PeerSnapshot]
    let stats: StatsSnapshot
    let logs: [String]

    enum CodingKeys: String, CodingKey {
        case role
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
        case voteTracker = "vote_tracker"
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
        anuncio: nil,
        cedula: nil,
        resultado: nil,
        voteTracker: nil,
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
