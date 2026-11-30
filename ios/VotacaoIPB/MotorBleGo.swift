import Foundation
import VotacaoBle

/// Ponte fina e segura sobre `VotacaoBle.xcframework` (Go `internal/blebridge`).
struct MotorBleGo: Sendable {
    private let decoder = JSONDecoder()

    /// Informa ao motor Go o fuso do aparelho, para os horários da Mesa (fila,
    /// alertas, "credenciado por Solicitação às HH:MM") saírem em hora local.
    func definirFusoHorario() {
        _ = dispatch(["cmd": "definir_fuso_horario", "offset_segundos": TimeZone.current.secondsFromGMT()])
    }

    init() {
        definirFusoHorario()
    }

    func startBoard(dataDir: String) -> ActionResult {
        decodeAction(dataDir.withCString { VotacaoBleStartBoard(UnsafeMutablePointer(mutating: $0)) })
    }

    func startVoter(pairingURI: String) -> ActionResult {
        decodeAction(pairingURI.withCString { VotacaoBleStartVoter(UnsafeMutablePointer(mutating: $0)) })
    }

    func confirmPairing() -> ActionResult {
        decodeAction(VotacaoBleConfirmPairing())
    }

    func stop() -> ActionResult {
        decodeAction(VotacaoBleStop())
    }

    func peerConnected(peerID: String, mtu: Int) -> ActionResult {
        decodeAction(peerID.withCString { VotacaoBlePeerConnected(UnsafeMutablePointer(mutating: $0), Int32(mtu)) })
    }

    func peerUpdateMTU(peerID: String, mtu: Int) -> ActionResult {
        decodeAction(peerID.withCString { VotacaoBlePeerUpdateMTU(UnsafeMutablePointer(mutating: $0), Int32(mtu)) })
    }

    func peerDisconnected(peerID: String) -> ActionResult {
        decodeAction(peerID.withCString { VotacaoBlePeerDisconnected(UnsafeMutablePointer(mutating: $0)) })
    }

    func onFrameReceived(peerID: String, frameData: Data) -> ActionResult {
        let b64 = frameData.base64EncodedString()
        return decodeAction(peerID.withCString { pid in
            b64.withCString { f64 in
                VotacaoBleOnFrameReceived(UnsafeMutablePointer(mutating: pid), UnsafeMutablePointer(mutating: f64))
            }
        })
    }

    func castVote(token: String, kind: Int, voteeID: UInt32) -> ActionResult {
        decodeAction(token.withCString { tok in
            VotacaoBleCastVote(UnsafeMutablePointer(mutating: tok), Int32(kind), voteeID)
        })
    }

    func tickRetransmit() -> ActionResult {
        decodeAction(VotacaoBleTickRetransmit())
    }

    func boardCloseRound() -> ActionResult {
        decodeAction(VotacaoBleBoardCloseRound())
    }

    func boardOpenNextRound() -> ActionResult {
        decodeAction(VotacaoBleBoardOpenNextRound())
    }

    func boardIngestVoteQR(_ qr: String) -> ActionResult {
        decodeAction(qr.withCString { VotacaoBleBoardIngestVoteQR(UnsafeMutablePointer(mutating: $0)) })
    }

    func dispatch(_ payload: [String: Any]) -> ActionResult {
        guard let data = try? JSONSerialization.data(withJSONObject: payload),
              let json = String(data: data, encoding: .utf8) else {
            return ActionResult(
                ok: false, error: "Falha ao codificar comando JSON", qrVote: nil,
                issuedToken: nil, reportText: nil, elections: nil, atribuicao: nil,
                send: nil, state: getState()
            )
        }
        return decodeAction(json.withCString { VotacaoBleDispatch(UnsafeMutablePointer(mutating: $0)) })
    }

    func getState() -> StateSnapshot {
        let json = consumeCString(VotacaoBleGetState())
        guard let data = json.data(using: .utf8),
              let snap = try? decoder.decode(StateSnapshot.self, from: data) else {
            return .idle
        }
        return snap
    }

    func verifyVectors() -> VectorCheckResult {
        let json = consumeCString(VotacaoBleVerifyVectors())
        guard let data = json.data(using: .utf8),
              let res = try? decoder.decode(VectorCheckResult.self, from: data) else {
            return VectorCheckResult(ok: false, error: "Falha ao decodificar resposta dos vetores", checks: nil)
        }
        return res
    }

    private func decodeAction(_ ptr: UnsafeMutablePointer<CChar>?) -> ActionResult {
        let json = consumeCString(ptr)
        guard let data = json.data(using: .utf8),
              let res = try? decoder.decode(ActionResult.self, from: data) else {
            return ActionResult(
                ok: false, error: "Resposta JSON inválida do motor Go", qrVote: nil,
                issuedToken: nil, reportText: nil, elections: nil, atribuicao: nil,
                send: nil, state: .idle
            )
        }
        return res
    }

    private func consumeCString(_ ptr: UnsafeMutablePointer<CChar>?) -> String {
        guard let ptr else { return "" }
        defer { VotacaoBleFree(ptr) }
        return String(cString: ptr)
    }
}
