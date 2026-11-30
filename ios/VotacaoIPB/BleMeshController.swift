@preconcurrency import CoreBluetooth
import Darwin
import Foundation
import Observation
import os
import UIKit

private let bleLogger = Logger(subsystem: "app.votacao.ipb", category: "ble")

@MainActor
@Observable
final class BleMeshController {
    private static let serviceUUID = CBUUID(string: "1B0B0001-766F-7461-6361-6F2D69706231")
    private static let charTXUUID  = CBUUID(string: "1B0B0002-766F-7461-6361-6F2D69706231")
    private static let charRXUUID  = CBUUID(string: "1B0B0003-766F-7461-6361-6F2D69706231")
    private static let maxCentralConnections = 4

    let motor = MotorBleGo()

    private(set) var state: StateSnapshot = .idle
    private(set) var centralStatusText: String = "Inativo"
    private(set) var peripheralStatusText: String = "Inativo"
    private(set) var isScanning: Bool = false
    private(set) var isAdvertising: Bool = false
    private(set) var lastError: String?
    private(set) var vectorCheck: VectorCheckResult?
    private(set) var radioLogs: [String] = []
    private(set) var elections: [ElectionListItem] = []
    private(set) var lastIssuedToken: (nome: String, token: String)?
    private(set) var lastReportText: String = ""
    /// Conflito do Credenciamento com quem já entrou por Solicitação (ADR-0017).
    private(set) var lastConflito: ConflitoSolicitacaoSnapshot?
    /// Token que chegou pela Solicitação de acesso aprovada, mostrado uma única vez.
    private(set) var tokenSolicitacaoRecebido: (nome: String, token: String)?
    private var tokensSolicitacaoEntregues: Set<String> = []
    /// Pedido em andamento guardado no aparelho (sobrevive a fechar o app).
    private(set) var solicitacaoGuardada: SolicitacaoGuardada? = SolicitacaoGuardada.carregar()
    private var restauracaoTentada = false
    var limitToOneDirectPeer: Bool = false {
        didSet { enforcePeerCapIfNeeded() }
    }

    private var bridge: CoreBluetoothBridge?
    private var centralManager: CBCentralManager?
    private var peripheralManager: CBPeripheralManager?

    // Lado Central (este iPhone conectando em outros Peripherals)
    private var retainedPeripherals: [UUID: CBPeripheral] = [:]
    private var txCharacteristics: [UUID: CBCharacteristic] = [:]
    private var centralWriteQueues: [UUID: [Data]] = [:]
    private var centralWriteInFlight: Set<UUID> = []
    private var centralReadyPeers: Set<UUID> = []

    // Lado Peripheral (outros Centrals conectando neste iPhone)
    private var rxCharacteristic: CBMutableCharacteristic?
    private var serviceAdded: Bool = false
    private var subscribedCentrals: [UUID: CBCentral] = [:]
    private var peripheralNotifyQueues: [UUID: [Data]] = [:]

    private var retransmitTask: Task<Void, Never>?

    // Automação E2E sem toque manual (via env vars do `devicectl process launch`)
    private var autoMode: String = ""
    private var autoExpectedSAS: String = ""
    private var autoToken: String = ""
    private var autoDupTest: Bool = false
    private var autoCloseAfter: Int = 0
    private var autoConfirmedPairing: Bool = false
    private var autoSentFirstVote: Bool = false
    private var autoLoggedFirstReceipt: Bool = false
    private var autoSentDupVote: Bool = false
    private var autoLoggedDupReceipt: Bool = false
    private var autoLoggedCedula: Bool = false
    private var autoLoggedResultado: Bool = false
    private var autoScheduledClose: Bool = false
    private var autoCloseTask: Task<Void, Never>?

    init() {
        self.state = motor.getState()
        configureAutomationFromEnvironment()
    }

    private func configureAutomationFromEnvironment() {
        let env = ProcessInfo.processInfo.environment
        guard let mode = env["SPIKE_AUTO_MODE"], !mode.isEmpty else { return }
        self.autoMode = mode
        self.autoExpectedSAS = env["SPIKE_AUTO_SAS"] ?? ""
        self.autoToken = env["SPIKE_AUTO_TOKEN"] ?? ""
        self.autoDupTest = env["SPIKE_AUTO_DUP_TEST"] == "1" || env["SPIKE_AUTO_DUP_TEST"] == "true"
        self.autoCloseAfter = Int(env["SPIKE_AUTO_CLOSE_AFTER"] ?? "0") ?? 0
        self.autoSol = env["SPIKE_AUTO_SOL"] == "1" || env["SPIKE_AUTO_SOL"] == "true"

        Task { @MainActor [weak self] in
            guard let self else { return }
            self.runVectorCheck()
            if let vc = self.vectorCheck {
                self.emitSpikeEvent([
                    "device": "ios",
                    "event": "VECTORS",
                    "ok": vc.ok,
                    "checks_count": vc.checks?.count ?? 0,
                    "error": vc.error ?? "",
                ])
            }
            if self.autoMode == "board" {
                self.startBoard()
                if self.state.role == "board", self.autoSol {
                    // Dois nomes novos (sem credenciamento) para a Solicitação pelo rol.
                    self.boardAddElector(nome: Self.solNomeRol, localNome: Self.solUnidade, nato: false, nascimento: "2000-01-01")
                    self.boardAddElector(nome: Self.solNomeDuplicada, localNome: Self.solUnidade, nato: false, nascimento: "2000-01-01")
                    self.boardAddElector(nome: Self.solNomeFechada, localNome: Self.solUnidade, nato: false, nascimento: "2000-01-01")
                }
                if self.state.role == "board", env["SPIKE_AUTO_LAN"] == "1" {
                    self.startLAN()
                }
                if self.state.role == "board" {
                    let tokens = (self.state.spikeTokens ?? []).map(\.token)
                    self.emitSpikeEvent([
                        "device": "ios",
                        "event": "BOARD_READY",
                        "sas": self.state.sas ?? "",
                        "election_id": self.state.electionID ?? "",
                        "local_name": self.state.localName ?? "",
                        "pairing_uri": self.state.pairingURI ?? "",
                        "cedula_count": self.state.cedula?.votaveis.count ?? 0,
                        "tokens": tokens,
                    ])
                }
            } else if self.autoMode == "voter" {
                self.startVoter(pairingURI: env["SPIKE_AUTO_URI"] ?? "")
                self.emitSpikeEvent([
                    "device": "ios",
                    "event": "VOTER_READY",
                    "paired": self.state.paired,
                ])
            }
        }
    }

    private func emitSpikeEvent(_ payload: [String: Any]) {
        guard let data = try? JSONSerialization.data(withJSONObject: payload, options: [.sortedKeys]),
              let line = String(data: data, encoding: .utf8) else { return }
        let out = "SPIKE_EVENT \(line)\n"
        fputs(out, stdout)
        fflush(stdout)
        bleLogger.notice("\(out, privacy: .public)")
    }

    private func driveAutomationIfNeeded() {
        guard !autoMode.isEmpty else { return }

        if autoMode == "board" {
            if autoSol {
                driveSolBoard()
                return
            }
            if autoCloseAfter > 0,
               !autoScheduledClose,
               let an = state.anuncio,
               an.electionStatus == 1,
               Int(an.votaramCount) >= autoCloseAfter {
                autoScheduledClose = true
                emitSpikeEvent([
                    "device": "ios",
                    "event": "VOTE_INGESTED",
                    "votaram": Int(an.votaramCount),
                    "peers": state.peers.map { ["id": $0.peerID, "mtu": $0.mtu] },
                ])
                // Aguarda 3s para o delegado concluir recibo + teste opcional de voto duplicado.
                autoCloseTask?.cancel()
                autoCloseTask = Task { @MainActor [weak self] in
                    try? await Task.sleep(for: .seconds(3))
                    guard let self, self.state.role == "board" else { return }
                    self.boardCloseRound()
                    self.emitSpikeEvent([
                        "device": "ios",
                        "event": "ROUND_CLOSED",
                        "has_round_secrets": self.state.stats.hasRoundSecrets,
                        "depositados": Int(self.state.resultado?.depositados ?? 0),
                        "eleito_id": Int(self.state.resultado?.eleitoID ?? 0),
                        "frames_tx": Int(self.state.stats.framesTX),
                        "frames_rx": Int(self.state.stats.framesRX),
                    ])
                }
            }
            return
        }

        // Modo voter automatizado
        if !state.paired, let pending = state.pendingPairing, !autoConfirmedPairing {
            emitSpikeEvent([
                "device": "ios",
                "event": "DISCOVERED",
                "sas": pending.sas,
                "entidade_nome": pending.entidadeNome,
            ])
            if autoExpectedSAS.isEmpty || pending.sas == autoExpectedSAS {
                autoConfirmedPairing = true
                confirmPairing()
            }
            return
        }

        if let ced = state.cedula, !autoLoggedCedula {
            autoLoggedCedula = true
            emitSpikeEvent([
                "device": "ios",
                "event": "CEDULA_RECEIVED",
                "round_id": Int(ced.roundID),
                "votaveis_count": ced.votaveis.count,
                "frames_rx": Int(state.stats.framesRX),
                "peers": state.peers.map { ["id": $0.peerID, "mtu": $0.mtu] },
            ])
        }

        if autoSol {
            driveSolVoter()
            return
        }

        if state.paired,
           let ced = state.cedula,
           state.anuncio?.electionStatus == 1,
           !autoSentFirstVote,
           autoToken.count == 4,
           let firstCand = ced.votaveis.first {
            autoSentFirstVote = true
            castVote(token: autoToken, kind: 1, voteeID: firstCand.electorID)
            emitSpikeEvent([
                "device": "ios",
                "event": "VOTE_SENT",
                "phase": "first",
                "round_id": Int(ced.roundID),
                "votee_id": Int(firstCand.electorID),
            ])
            return
        }

        if let tr = state.voteTracker, !tr.pending {
            if autoSentFirstVote && !autoLoggedFirstReceipt {
                autoLoggedFirstReceipt = true
                emitSpikeEvent([
                    "device": "ios",
                    "event": "RECEIPT",
                    "phase": "first",
                    "status": tr.statusText,
                    "latency_ms": Int(tr.latencyMS),
                    "attempts": tr.attempts,
                    "peers": state.peers.map { ["id": $0.peerID, "mtu": $0.mtu] },
                ])
                if autoDupTest, !autoSentDupVote, let ced = state.cedula, let cand = ced.votaveis.last {
                    autoSentDupVote = true
                    castVote(token: autoToken, kind: 1, voteeID: cand.electorID)
                    emitSpikeEvent([
                        "device": "ios",
                        "event": "VOTE_SENT",
                        "phase": "dup",
                        "round_id": Int(ced.roundID),
                    ])
                }
            } else if autoSentDupVote && !autoLoggedDupReceipt {
                autoLoggedDupReceipt = true
                emitSpikeEvent([
                    "device": "ios",
                    "event": "RECEIPT",
                    "phase": "dup",
                    "status": tr.statusText,
                    "latency_ms": Int(tr.latencyMS),
                    "attempts": tr.attempts,
                ])
            }
        }

        if let res = state.resultado, !autoLoggedResultado {
            autoLoggedResultado = true
            emitSpikeEvent([
                "device": "ios",
                "event": "RESULTADO_RECEIVED",
                "round_id": Int(res.roundID),
                "depositados": Int(res.depositados),
                "eleito_id": Int(res.eleitoID),
                "linhas_count": res.linhas.count,
                "frames_rx": Int(state.stats.framesRX),
                "frames_tx": Int(state.stats.framesTX),
            ])
        }
    }

    // MARK: - Automação E2E da Solicitação de acesso (ADR-0017)
    // Mesa: decide a fila sozinha pelas mesmas ações da tela (solNomeRol:
    // aprova; fora do rol: recusa o 1º pedido e aprova o 2º com os dados
    // conferidos; outros nomes ficam pendentes) e fecha o recebimento assim que
    // surge o alerta de tentativa duplicada.
    // Delegado (sem Token) percorre as fases:
    //   1 fora do rol -> RECUSADA        2 fora do rol de novo -> APROVADA, vota
    //   3 solNomeRol -> APROVADA, vota   4 solNomeDuplicada -> fica pendente
    //   5 solNomeDuplicada de novo, com chave nova (para a Mesa é outro
    //     aparelho; o rol só traz quem ainda não foi credenciado) -> DUPLICADA
    //   6 solNomeFechada, já com o recebimento fechado na Mesa -> FECHADA
    // A fase 6 sai no mesmo instante em que a DUPLICADA chega: o pedido parte
    // antes do ANUNCIO_MESA com o recebimento fechado e a Mesa responde FECHADA.
    // Constantes iguais às do app Android.
    static let solNomeRol = "Zeca Novo E2E"
    static let solNomeDuplicada = "Teo Disputado E2E"
    static let solNomeFechada = "Ana Tardia E2E"
    static let solForaNome = "Visitante Fora do Rol"
    static let solForaNascimento = "2001-05-10"
    static let solUnidade = "IPB Central"
    private static let solDecisao: Duration = .seconds(6)
    private static let solPasso: Duration = .seconds(5)
    private static let solUltimaFase = 6

    private var autoSol = false
    private var solDecididas: Set<Int64> = []
    private var solForaDoRolVistas = 0
    private var solRecebimentoFechado = false
    private var solTasks: [Task<Void, Never>] = []
    private var solFase = 0
    private var solFaseEnviada = false
    private var solEnviando = false
    private var solAguardando = false
    private var solUltimoStatus = ""
    private var solVotoEnviado = false
    private var solReciboLogado = false
    private var solReciboAnterior = ""

    private func cancelSolTasks() {
        for t in solTasks { t.cancel() }
        solTasks.removeAll()
    }

    private func solDepois(_ espera: Duration, _ bloco: @escaping @MainActor (BleMeshController) -> Void) {
        let t = Task { @MainActor [weak self] in
            try? await Task.sleep(for: espera)
            guard !Task.isCancelled, let self, self.autoSol else { return }
            bloco(self)
        }
        solTasks.append(t)
    }

    private func solEvent(_ event: String, _ campos: [String: Any]) {
        var p = campos
        p["device"] = "ios"
        p["event"] = event
        emitSpikeEvent(p)
    }

    private func driveSolBoard() {
        guard let b = state.board else { return }
        for sol in b.solicitacoes where !solDecididas.contains(sol.id) {
            solDecididas.insert(sol.id)
            var foraIdx = 0
            if !sol.noRol {
                solForaDoRolVistas += 1
                foraIdx = solForaDoRolVistas
            }
            solEvent("SOL_MESA_PENDENTE", [
                "id": sol.id, "nome": sol.nome, "no_rol": sol.noRol, "pendentes": b.solicitacoes.count,
            ])
            if sol.noRol && sol.nome != Self.solNomeRol { continue } // fica pendente
            solDepois(Self.solDecisao) { c in
                guard c.state.role == "board" else { return }
                let acao: String
                if sol.noRol {
                    c.boardAprovarSolicitacao(id: sol.id)
                    acao = "aprovada"
                } else if foraIdx == 1 {
                    c.boardRecusarSolicitacao(id: sol.id)
                    acao = "recusada"
                } else {
                    c.boardAprovarSolicitacaoEditada(
                        id: sol.id, nome: sol.nome, localNome: sol.localNome,
                        nascimento: sol.nascimento, nato: sol.nato
                    )
                    acao = "aprovada"
                }
                let r = c.state.board?.resumoSolicitacoes
                c.solEvent("SOL_MESA_DECIDIU", [
                    "id": sol.id, "nome": sol.nome, "acao": acao,
                    "ok": c.lastError == nil, "error": c.lastError ?? "",
                    "credenciados": r?.credenciados ?? -1, "recusadas": r?.recusadas ?? -1,
                ])
            }
        }
        if !solRecebimentoFechado, let al = b.alertasSolicitacao.first {
            solRecebimentoFechado = true
            solEvent("SOL_MESA_ALERTA", ["nome": al.nome])
            boardDefinirRecebimentoSolicitacoes(aberto: false)
            solEvent("SOL_MESA_RECEBIMENTO_FECHADO", [
                "ok": lastError == nil, "error": lastError ?? "",
                "abertas": state.board?.solicitacoesAbertas ?? true,
            ])
        }
    }

    private func driveSolVoter() {
        guard state.paired, !solEnviando, !solAguardando, solFase <= Self.solUltimaFase, let an = state.anuncio else { return }
        let rol = state.rol ?? []
        if solFase == 0 {
            let nomes = [Self.solNomeRol, Self.solNomeDuplicada, Self.solNomeFechada]
            guard nomes.allSatisfy({ n in rol.contains(where: { $0.nome == n }) }) else { return }
            solEvent("SOL_ROL_RECEBIDO", ["rol_count": rol.count])
            solFase = 1
        }
        if !solFaseEnviada {
            solFaseEnviada = true
            solUltimoStatus = ""
            solVotoEnviado = false
            solReciboLogado = false
            let abertas = an.solicitacoesAbertas ?? true
            solEnviando = true
            if solFase <= 2 {
                voterSolicitarAcessoForaDoRol(
                    nome: Self.solForaNome, localNome: Self.solUnidade,
                    nascimento: Self.solForaNascimento, nato: false
                )
            } else {
                let nome: String
                switch solFase {
                case 3: nome = Self.solNomeRol
                case 4, 5: nome = Self.solNomeDuplicada
                default: nome = Self.solNomeFechada
                }
                if let n = (state.rol ?? []).first(where: { $0.nome == nome }) {
                    voterSolicitarAcesso(electorID: n.electorID)
                } else {
                    lastError = "\(nome) não está no rol recebido"
                }
            }
            solEnviando = false
            let err = lastError ?? ""
            solEvent("SOL_PEDIDO_ENVIADO", [
                "fase": solFase, "ok": err.isEmpty, "error": err, "anuncio_abertas": abertas,
            ])
            if !err.isEmpty {
                // Bloqueio no próprio aparelho (ex.: o anúncio já mostra o recebimento fechado).
                solEvent("SOL_STATUS", ["fase": solFase, "status": "bloqueio_local", "error": err])
                solAvancar()
                return
            }
        }
        guard let sol = state.solicitacao else { return }
        let token = sol.token ?? ""
        if sol.status != solUltimoStatus {
            solUltimoStatus = sol.status
            solEvent("SOL_STATUS", [
                "fase": solFase, "status": sol.status, "nome": sol.nome,
                "fora_do_rol": sol.foraDoRol, "attempts": sol.attempts, "token_len": token.count,
            ])
        }
        if sol.status == "enviando" { return }
        if sol.status == "pendente" {
            if solFase == 4 { solAvancar() }
            return
        }
        if sol.status == "aprovada" {
            guard token.count == 4 else { return }
            if !solVotoEnviado {
                guard let ced = state.cedula, an.electionStatus == 1, let alvo = ced.votaveis.first else { return }
                solVotoEnviado = true
                solReciboAnterior = state.voteTracker?.receiptID ?? ""
                solEvent("VOTE_SENT", [
                    "phase": "sol\(solFase)", "round_id": Int(ced.roundID), "votee_id": Int(alvo.electorID),
                ])
                solEnviando = true
                castVote(token: token, kind: 1, voteeID: alvo.electorID)
                solEnviando = false
                return
            }
            guard let tr = state.voteTracker, !tr.pending, tr.receiptID != solReciboAnterior else { return }
            if !solReciboLogado {
                solReciboLogado = true
                solEvent("RECEIPT", [
                    "phase": "sol\(solFase)", "status": tr.statusText,
                    "latency_ms": Int(tr.latencyMS), "attempts": tr.attempts,
                ])
            }
        }
        solAvancar()
    }

    private func solAvancar() {
        let fase = solFase
        let proxima: (BleMeshController) -> Void = { c in
            c.solFase = fase + 1
            c.solFaseEnviada = false
            if c.solFase > Self.solUltimaFase {
                c.solEvent("SOL_FIM", ["frames_rx": Int(c.state.stats.framesRX)])
            }
        }
        if fase == 5 {
            // Sem pausa: o pedido da fase 6 precisa sair antes do anúncio de recebimento fechado.
            proxima(self)
            driveSolVoter()
            return
        }
        solAguardando = true
        solDepois(Self.solPasso) { c in
            c.solAguardando = false
            proxima(c)
            c.driveSolVoter()
        }
    }

    // MARK: - Ações da UI

    private var electionsDir: String {
        let docs = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask).first!
        return docs.appendingPathComponent("eleicoes", isDirectory: true).path
    }

    func refreshElections() {
        let res = motor.dispatch(["cmd": "list_elections", "data_dir": electionsDir])
        if res.ok {
            elections = res.elections ?? []
        }
    }

    func createElection(ambito: String, sociedade: String, nome: String, ano: Int) {
        lastError = nil
        let res = motor.dispatch([
            "cmd": "create_election",
            "data_dir": electionsDir,
            "ambito": ambito,
            "sociedade": sociedade,
            "nome": nome,
            "ano": ano,
        ])
        applyAction(res)
        if res.ok {
            startBluetoothStack()
            refreshElections()
        }
    }

    func openElection(file: String) {
        lastError = nil
        let res = motor.dispatch([
            "cmd": "open_election",
            "data_dir": electionsDir,
            "file": file,
        ])
        applyAction(res)
        if res.ok {
            startBluetoothStack()
        }
    }

    func deleteElection(file: String) {
        lastError = nil
        let res = motor.dispatch([
            "cmd": "delete_election",
            "data_dir": electionsDir,
            "file": file,
        ])
        applyAction(res)
        refreshElections()
    }

    func startBoard() {
        lastError = nil
        let docs = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask).first!
        let dir = docs.appendingPathComponent("ble-spike", isDirectory: true).path
        let res = motor.startBoard(dataDir: dir)
        applyAction(res)
        if res.ok {
            startBluetoothStack()
        }
    }

    func boardAddLocal(nome: String) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_add_local", "nome": nome]))
    }

    func boardAddElector(nome: String, localNome: String, nato: Bool, nascimento: String) {
        lastError = nil
        applyAction(motor.dispatch([
            "cmd": "board_add_elector",
            "nome": nome,
            "local_nome": localNome,
            "nato": nato,
            "nascimento": nascimento,
        ]))
    }

    func boardDeleteElector(id: Int64) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_delete_elector", "elector_id": id]))
    }

    func boardCredenciar(id: Int64, nome: String) {
        lastError = nil
        let res = motor.dispatch(["cmd": "board_credenciar", "elector_id": id])
        applyAction(res)
        if !res.ok, let conflito = res.conflito {
            lastError = nil
            lastConflito = conflito
        }
        if res.ok, let tok = res.issuedToken, !tok.isEmpty {
            lastIssuedToken = (nome: nome, token: tok)
        }
    }

    func boardSetPresente(id: Int64, presente: Bool) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_set_presente", "elector_id": id, "presente": presente]))
    }

    func boardReemitirToken() {
        lastError = nil
        let res = motor.dispatch(["cmd": "board_reemitir_token"])
        applyAction(res)
        if res.ok, let tok = res.issuedToken, !tok.isEmpty {
            lastIssuedToken = (nome: "Token reemitido", token: tok)
        }
    }

    func clearIssuedToken() {
        lastIssuedToken = nil
    }

    func clearConflito() {
        lastConflito = nil
    }

    // MARK: Solicitação de acesso — Mesa

    func boardAprovarSolicitacao(id: Int64) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_aprovar_solicitacao", "solicitacao_id": id]))
    }

    func boardAprovarSolicitacaoEditada(id: Int64, nome: String, localNome: String, nascimento: String, nato: Bool) {
        lastError = nil
        applyAction(motor.dispatch([
            "cmd": "board_aprovar_solicitacao_editada",
            "solicitacao_id": id,
            "nome": nome,
            "local_nome": localNome,
            "nascimento": nascimento,
            "nato": nato,
        ]))
    }

    func boardRecusarSolicitacao(id: Int64) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_recusar_solicitacao", "solicitacao_id": id]))
    }

    func boardDefinirRecebimentoSolicitacoes(aberto: Bool) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_definir_recebimento_solicitacoes", "aberto": aberto]))
    }

    func boardDispensarAlertaSolicitacao(id: Int64) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_dispensar_alerta_solicitacao", "alerta_id": id]))
    }

    // MARK: Solicitação de acesso — Delegado (BLE)

    func voterSolicitarAcesso(electorID: UInt32) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "voter_solicitar_acesso", "elector_id": electorID]))
    }

    func voterSolicitarAcessoForaDoRol(nome: String, localNome: String, nascimento: String, nato: Bool) {
        lastError = nil
        applyAction(motor.dispatch([
            "cmd": "voter_solicitar_acesso_fora_do_rol",
            "nome": nome,
            "local_nome": localNome,
            "nascimento": nascimento,
            "nato": nato,
        ]))
    }

    /// Reenvia o pedido agora (mesmo nonce) — usado ao voltar para o app.
    func voterConsultarSolicitacao() {
        guard state.role == "voter", let sol = state.solicitacao,
              SolicitacaoAcesso.aviso(status: sol.status).aguardando else { return }
        applyAction(motor.dispatch(["cmd": "voter_consultar_solicitacao"]))
    }

    func clearTokenSolicitacao() {
        tokenSolicitacaoRecebido = nil
    }

    /// Retoma o pedido guardado: pareia de novo com a mesma eleição; ao parear,
    /// `sincronizarSolicitacaoGuardada` reenvia o mesmo pedido.
    func continuarSolicitacaoGuardada() {
        guard let g = solicitacaoGuardada else { return }
        startVoter(pairingURI: g.pairingURI)
    }

    func descartarSolicitacaoGuardada() {
        SolicitacaoGuardada.apagar()
        solicitacaoGuardada = nil
    }

    private func sincronizarSolicitacaoGuardada() {
        guard state.role == "voter", state.paired else { return }
        let acao = SolicitacaoAcesso.sincronizarGuardada(
            solicitacao: state.solicitacao,
            pairingURI: state.pairingURI,
            guardada: solicitacaoGuardada,
            jaTentouRestaurar: restauracaoTentada
        )
        switch acao {
        case .nada:
            break
        case .guardar(let nova):
            nova.gravar()
            solicitacaoGuardada = nova
        case .limpar:
            descartarSolicitacaoGuardada()
        case .restaurar(let salva):
            restauracaoTentada = true
            let res = motor.dispatch(["cmd": "voter_restaurar_solicitacao", "solicitacao_salva": salva])
            if !res.ok {
                descartarSolicitacaoGuardada()
            }
            applyAction(res)
        }
    }

    func boardDeclararAbertura() {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_declarar_abertura"]))
    }

    func boardOpenPosition(id: Int64, indicados: [Int64] = []) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_open_position", "position_id": id, "indicados": indicados]))
    }

    func boardUndoLast() {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "board_undo_last"]))
    }

    func boardSetEleicaoEncerrada(_ encerrar: Bool) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": encerrar ? "board_encerrar_eleicao" : "board_reabrir_eleicao"]))
    }

    func boardGenerateReport() -> String {
        let res = motor.dispatch(["cmd": "board_report"])
        if res.ok, let txt = res.reportText {
            lastReportText = txt
            return txt
        }
        return ""
    }

    func voterValidateToken(_ token: String) {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "voter_validate_token", "token": token]))
    }

    func atribuicaoPorRef(_ ref: String) -> AtribuicaoSnapshot? {
        let res = motor.dispatch(["cmd": "atribuicao_por_ref", "ref": ref])
        return res.ok ? res.atribuicao : nil
    }

    func startVoter(pairingURI: String) {
        lastError = nil
        let res = motor.startVoter(pairingURI: pairingURI)
        applyAction(res)
        if res.ok {
            startBluetoothStack()
        }
    }

    func confirmPairing() {
        lastError = nil
        let res = motor.confirmPairing()
        applyAction(res)
        if res.ok {
            restartAdvertisingWithCurrentName()
        }
    }

    func castVote(token: String, kind: Int, voteeID: UInt32) {
        lastError = nil
        let res = motor.castVote(token: token, kind: kind, voteeID: voteeID)
        applyAction(res)
    }

    func boardCloseRound() {
        lastError = nil
        applyAction(motor.boardCloseRound())
    }

    func boardOpenNextRound() {
        lastError = nil
        applyAction(motor.boardOpenNextRound())
    }

    func boardIngestVoteQR(_ qr: String) {
        lastError = nil
        applyAction(motor.boardIngestVoteQR(qr))
    }

    func runVectorCheck() {
        let res = motor.verifyVectors()
        vectorCheck = res
        logRadio("Autoteste vetores v1: \(res.ok ? "OK" : "FALHA (\(res.error ?? ""))")")
    }

    func stop() {
        cancelSolTasks()
        restauracaoTentada = false
        autoCloseTask?.cancel()
        autoCloseTask = nil
        retransmitTask?.cancel()
        retransmitTask = nil

        if let cm = centralManager {
            cm.stopScan()
            for p in retainedPeripherals.values {
                cm.cancelPeripheralConnection(p)
            }
        }
        if let pm = peripheralManager {
            pm.stopAdvertising()
            pm.removeAllServices()
        }

        retainedPeripherals.removeAll()
        txCharacteristics.removeAll()
        centralWriteQueues.removeAll()
        centralWriteInFlight.removeAll()
        centralReadyPeers.removeAll()

        rxCharacteristic = nil
        serviceAdded = false
        subscribedCentrals.removeAll()
        peripheralNotifyQueues.removeAll()

        centralManager = nil
        peripheralManager = nil
        bridge = nil

        isScanning = false
        isAdvertising = false
        centralStatusText = "Inativo"
        peripheralStatusText = "Inativo"
        UIApplication.shared.isIdleTimerDisabled = false

        applyAction(motor.stop())
    }

    func allLogsText() -> String {
        (state.logs + radioLogs).sorted().joined(separator: "\n")
    }

    // MARK: - Rede local (Wi-Fi / Navegador / Telão)

    func startLAN() {
        lastError = nil
        let host = Self.detectLocalIPv4()
        let res = motor.dispatch([
            "cmd": "lan_start",
            "addr": ":8090",
            "host": host,
        ])
        applyAction(res)
        if res.ok, let url = state.lan?.url {
            logRadio("Rede local ativa em \(url)")
        }
    }

    func stopLAN() {
        lastError = nil
        applyAction(motor.dispatch(["cmd": "lan_stop"]))
        logRadio("Rede local desativada")
    }

    /// Detecta o endereço IPv4 local do aparelho (preferindo Wi-Fi `en0` ou
    /// Acesso Pessoal `bridge100`). Retorna vazio se offline, deixando o Go
    /// aplicar fallback.
    static func detectLocalIPv4() -> String {
        var ifaddr: UnsafeMutablePointer<ifaddrs>?
        guard getifaddrs(&ifaddr) == 0, let firstAddr = ifaddr else { return "" }
        defer { freeifaddrs(ifaddr) }

        var preferred: [String: String] = [:]
        var fallback = ""

        var ptr: UnsafeMutablePointer<ifaddrs>? = firstAddr
        while let current = ptr {
            defer { ptr = current.pointee.ifa_next }
            let flags = Int32(current.pointee.ifa_flags)
            guard (flags & IFF_UP) != 0, (flags & IFF_LOOPBACK) == 0 else { continue }
            guard let addr = current.pointee.ifa_addr, addr.pointee.sa_family == UInt8(AF_INET) else { continue }

            var hostBuf = [CChar](repeating: 0, count: Int(NI_MAXHOST))
            let err = getnameinfo(
                addr,
                socklen_t(addr.pointee.sa_len),
                &hostBuf,
                socklen_t(hostBuf.count),
                nil,
                0,
                NI_NUMERICHOST
            )
            guard err == 0 else { continue }
            let ip = String(decoding: hostBuf.prefix { $0 != 0 }.map(UInt8.init(bitPattern:)), as: UTF8.self)
            if ip.hasPrefix("169.254.") || ip.hasPrefix("127.") { continue }
            let name = String(cString: current.pointee.ifa_name)
            preferred[name] = ip
            if fallback.isEmpty { fallback = ip }
        }

        if let wifi = preferred["en0"] { return wifi }
        if let hotspot = preferred["bridge100"] { return hotspot }
        if let alt = preferred["en1"] { return alt }
        return fallback
    }

    // MARK: - Ciclo de vida CoreBluetooth

    private func startBluetoothStack() {
        UIApplication.shared.isIdleTimerDisabled = true

        let cbBridge = CoreBluetoothBridge(owner: self)
        self.bridge = cbBridge

        self.centralManager = CBCentralManager(delegate: cbBridge, queue: .main)
        self.peripheralManager = CBPeripheralManager(delegate: cbBridge, queue: .main)

        retransmitTask?.cancel()
        retransmitTask = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(2))
                guard let self, self.state.role != "idle" else { continue }
                let prevVer = self.state.anuncio?.stateVer
                let prevPresentes = self.state.board?.quorum.presentes
                let prevFila = self.state.board?.solicitacoes.map(\.id)
                let prevAlertas = self.state.board?.alertasSolicitacao.count
                let prevAberto = self.state.board?.solicitacoesAbertas
                let prevSol = self.state.solicitacao.map { "\($0.status)|\($0.token ?? "")" }
                let res = self.motor.tickRetransmit()
                let changed = (res.send?.isEmpty == false)
                    || res.state.anuncio?.stateVer != prevVer
                    || res.state.board?.quorum.presentes != prevPresentes
                    || res.state.board?.solicitacoes.map(\.id) != prevFila
                    || res.state.board?.alertasSolicitacao.count != prevAlertas
                    || res.state.board?.solicitacoesAbertas != prevAberto
                    || res.state.solicitacao.map({ "\($0.status)|\($0.token ?? "")" }) != prevSol
                if changed {
                    self.applyAction(res)
                }
            }
        }
    }

    private func currentAdvertisingLocalName() -> String {
        if let name = state.localName, !name.isEmpty {
            return name
        }
        return "VP1-SCAN"
    }

    private func restartAdvertisingWithCurrentName() {
        guard let pm = peripheralManager, pm.state == .poweredOn, serviceAdded else { return }
        pm.stopAdvertising()
        startAdvertisingOn(pm)
    }

    private func startAdvertisingOn(_ pm: CBPeripheralManager) {
        let localName = currentAdvertisingLocalName()
        pm.startAdvertising([
            CBAdvertisementDataServiceUUIDsKey: [Self.serviceUUID],
            CBAdvertisementDataLocalNameKey: localName,
        ])
        logRadio("Advertising iniciado: \(localName)")
    }

    // MARK: - Despacho de frames gerados pelo motor Go

    private func applyAction(_ res: ActionResult) {
        self.state = res.state
        if let sol = res.state.solicitacao, sol.status == "aprovada",
           let tok = sol.token, !tok.isEmpty, !tokensSolicitacaoEntregues.contains(tok) {
            tokensSolicitacaoEntregues.insert(tok)
            tokenSolicitacaoRecebido = (nome: sol.nome, token: tok)
        }
        sincronizarSolicitacaoGuardada()
        if !res.ok, let err = res.error {
            self.lastError = err
            bleLogger.error("Erro motor Go: \(err, privacy: .public)")
        }
        if let sends = res.send {
            for target in sends {
                enqueueOutbound(peerID: target.peerID, framesBase64: target.frames)
            }
        }
        enforcePeerCapIfNeeded()
        driveAutomationIfNeeded()
    }

    private func isAtDirectPeerCap() -> Bool {
        state.role == "board" && limitToOneDirectPeer && !state.peers.isEmpty
    }

    private func enforcePeerCapIfNeeded() {
        guard state.role == "board" else { return }
        if isAtDirectPeerCap() {
            if isScanning {
                centralManager?.stopScan()
                isScanning = false
                logRadio("Modo multi-hop (1 par): scan pausado")
            }
            if isAdvertising {
                peripheralManager?.stopAdvertising()
                isAdvertising = false
                logRadio("Modo multi-hop (1 par): advertising pausado")
            }
        } else {
            if let cm = centralManager, cm.state == .poweredOn, !isScanning {
                cm.scanForPeripherals(
                    withServices: [Self.serviceUUID],
                    options: [CBCentralManagerScanOptionAllowDuplicatesKey: false]
                )
                isScanning = true
            }
            if let pm = peripheralManager, pm.state == .poweredOn, serviceAdded, !isAdvertising {
                startAdvertisingOn(pm)
            }
        }
    }

    private func enqueueOutbound(peerID: String, framesBase64: [String]) {
        let decoded = framesBase64.compactMap { Data(base64Encoded: $0) }
        guard !decoded.isEmpty else { return }

        if peerID.hasPrefix("C-"), let uuid = UUID(uuidString: String(peerID.dropFirst(2))) {
            centralWriteQueues[uuid, default: []].append(contentsOf: decoded)
            drainCentralWrites(for: uuid)
        } else if peerID.hasPrefix("P-"), let uuid = UUID(uuidString: String(peerID.dropFirst(2))) {
            peripheralNotifyQueues[uuid, default: []].append(contentsOf: decoded)
            drainPeripheralNotifications(for: uuid)
        }
    }

    private func drainCentralWrites(for uuid: UUID) {
        guard !centralWriteInFlight.contains(uuid),
              let peripheral = retainedPeripherals[uuid],
              peripheral.state == .connected,
              let txChar = txCharacteristics[uuid],
              var queue = centralWriteQueues[uuid],
              !queue.isEmpty else {
            return
        }
        let frame = queue.removeFirst()
        centralWriteQueues[uuid] = queue
        centralWriteInFlight.insert(uuid)
        peripheral.writeValue(frame, for: txChar, type: .withResponse)
    }

    private func drainPeripheralNotifications(for uuid: UUID) {
        guard let pm = peripheralManager,
              let rxChar = rxCharacteristic,
              let central = subscribedCentrals[uuid],
              var queue = peripheralNotifyQueues[uuid],
              !queue.isEmpty else {
            return
        }
        while !queue.isEmpty {
            let nextFrame = queue[0]
            let sent = pm.updateValue(nextFrame, for: rxChar, onSubscribedCentrals: [central])
            if sent {
                queue.removeFirst()
            } else {
                // Fila TX BLE cheia: CoreBluetooth chama peripheralManagerIsReadyToUpdateSubscribers.
                break
            }
        }
        peripheralNotifyQueues[uuid] = queue
    }

    private func drainAllPeripheralNotifications() {
        for uuid in Array(peripheralNotifyQueues.keys) {
            drainPeripheralNotifications(for: uuid)
        }
    }

    // MARK: - Callbacks Central (chamados no MainActor)

    fileprivate func handleCentralState(_ cm: CBCentralManager) {
        centralStatusText = describeCBState(cm.state)
        logRadio("Central: \(centralStatusText)")
        guard cm.state == .poweredOn else {
            isScanning = false
            return
        }
        cm.scanForPeripherals(
            withServices: [Self.serviceUUID],
            options: [CBCentralManagerScanOptionAllowDuplicatesKey: false]
        )
        isScanning = true
        logRadio("Scan BLE iniciado para \(Self.serviceUUID.uuidString)")
    }

    fileprivate func handleDidDiscover(
        _ cm: CBCentralManager,
        peripheral: CBPeripheral,
        advertisementData: [String: Any],
        rssi: NSNumber
    ) {
        let uuid = peripheral.identifier
        guard retainedPeripherals[uuid] == nil else { return }
        let cap = (state.role == "board" && limitToOneDirectPeer) ? 1 : Self.maxCentralConnections
        guard !isAtDirectPeerCap(), retainedPeripherals.count < cap else { return }

        let advName = (advertisementData[CBAdvertisementDataLocalNameKey] as? String) ?? peripheral.name ?? "sem-nome"
        logRadio("Descoberto \(advName) (\(uuid.uuidString.prefix(8))) RSSI=\(rssi)")

        retainedPeripherals[uuid] = peripheral
        peripheral.delegate = bridge
        cm.connect(peripheral, options: nil)
    }

    fileprivate func handleDidConnect(_ peripheral: CBPeripheral) {
        let uuid = peripheral.identifier
        logRadio("Conectado (Central) a \(uuid.uuidString.prefix(8)); descobrindo serviço...")
        peripheral.discoverServices([Self.serviceUUID])
    }

    fileprivate func handleDidFailToConnect(_ peripheral: CBPeripheral, error: Error?) {
        let uuid = peripheral.identifier
        logRadio("Falha ao conectar \(uuid.uuidString.prefix(8)): \(error?.localizedDescription ?? "desconhecido")")
        cleanupCentralPeer(uuid)
    }

    fileprivate func handleDidDisconnect(_ cm: CBCentralManager, peripheral: CBPeripheral, error: Error?) {
        let uuid = peripheral.identifier
        logRadio("Desconectado (Central) \(uuid.uuidString.prefix(8)): \(error?.localizedDescription ?? "limpo")")
        let wasReady = centralReadyPeers.contains(uuid)
        cleanupCentralPeer(uuid)
        if wasReady {
            applyAction(motor.peerDisconnected(peerID: "C-\(uuid.uuidString)"))
        }
        // Reinicia scan para reconectar automaticamente se o par voltar.
        if cm.state == .poweredOn, state.role != "idle" {
            cm.stopScan()
            cm.scanForPeripherals(
                withServices: [Self.serviceUUID],
                options: [CBCentralManagerScanOptionAllowDuplicatesKey: false]
            )
            isScanning = true
        }
    }

    fileprivate func handleDidDiscoverServices(_ peripheral: CBPeripheral, error: Error?) {
        if let error {
            logRadio("Erro discoverServices: \(error.localizedDescription)")
            centralManager?.cancelPeripheralConnection(peripheral)
            return
        }
        guard let svc = peripheral.services?.first(where: { $0.uuid == Self.serviceUUID }) else {
            logRadio("Serviço votacao-ipb ausente em \(peripheral.identifier.uuidString.prefix(8))")
            centralManager?.cancelPeripheralConnection(peripheral)
            return
        }
        peripheral.discoverCharacteristics([Self.charTXUUID, Self.charRXUUID], for: svc)
    }

    fileprivate func handleDidDiscoverCharacteristics(_ peripheral: CBPeripheral, service: CBService, error: Error?) {
        if let error {
            logRadio("Erro discoverCharacteristics: \(error.localizedDescription)")
            centralManager?.cancelPeripheralConnection(peripheral)
            return
        }
        var foundTX: CBCharacteristic?
        var foundRX: CBCharacteristic?
        for c in service.characteristics ?? [] {
            if c.uuid == Self.charTXUUID { foundTX = c }
            if c.uuid == Self.charRXUUID { foundRX = c }
        }
        guard let tx = foundTX, let rx = foundRX else {
            logRadio("Características TX/RX ausentes em \(peripheral.identifier.uuidString.prefix(8))")
            centralManager?.cancelPeripheralConnection(peripheral)
            return
        }
        txCharacteristics[peripheral.identifier] = tx
        peripheral.setNotifyValue(true, for: rx)
    }

    fileprivate func handleDidUpdateNotificationState(_ peripheral: CBPeripheral, characteristic: CBCharacteristic, error: Error?) {
        let uuid = peripheral.identifier
        if let error {
            logRadio("Erro Notify RX em \(uuid.uuidString.prefix(8)): \(error.localizedDescription)")
            centralManager?.cancelPeripheralConnection(peripheral)
            return
        }
        guard characteristic.uuid == Self.charRXUUID, characteristic.isNotifying else { return }

        // Estima o ATT MTU efetivo a partir do limite sem fragmentação ATT Long Write.
        let maxNoResp = peripheral.maximumWriteValueLength(for: .withoutResponse)
        let mtu = max(23, min(517, maxNoResp + 3))
        centralReadyPeers.insert(uuid)
        logRadio("Link Central pronto: \(uuid.uuidString.prefix(8)) MTU=\(mtu)")
        applyAction(motor.peerConnected(peerID: "C-\(uuid.uuidString)", mtu: mtu))
    }

    fileprivate func handleDidWriteValue(_ peripheral: CBPeripheral, characteristic: CBCharacteristic, error: Error?) {
        let uuid = peripheral.identifier
        centralWriteInFlight.remove(uuid)
        if let error {
            logRadio("Erro writeValue em \(uuid.uuidString.prefix(8)): \(error.localizedDescription)")
        }
        drainCentralWrites(for: uuid)
    }

    fileprivate func handleDidUpdateValue(_ peripheral: CBPeripheral, characteristic: CBCharacteristic, error: Error?) {
        if let error {
            logRadio("Erro RX notify de \(peripheral.identifier.uuidString.prefix(8)): \(error.localizedDescription)")
            return
        }
        guard characteristic.uuid == Self.charRXUUID, let data = characteristic.value, !data.isEmpty else { return }
        applyAction(motor.onFrameReceived(peerID: "C-\(peripheral.identifier.uuidString)", frameData: data))
    }

    private func cleanupCentralPeer(_ uuid: UUID) {
        retainedPeripherals.removeValue(forKey: uuid)
        txCharacteristics.removeValue(forKey: uuid)
        centralWriteQueues.removeValue(forKey: uuid)
        centralWriteInFlight.remove(uuid)
        centralReadyPeers.remove(uuid)
    }

    // MARK: - Callbacks Peripheral (chamados no MainActor)

    fileprivate func handlePeripheralState(_ pm: CBPeripheralManager) {
        peripheralStatusText = describeCBState(pm.state)
        logRadio("Peripheral: \(peripheralStatusText)")
        guard pm.state == .poweredOn else {
            isAdvertising = false
            return
        }
        guard !serviceAdded else {
            startAdvertisingOn(pm)
            return
        }

        let tx = CBMutableCharacteristic(
            type: Self.charTXUUID,
            properties: [.write, .writeWithoutResponse],
            value: nil,
            permissions: [.writeable]
        )
        let rx = CBMutableCharacteristic(
            type: Self.charRXUUID,
            properties: [.notify],
            value: nil,
            permissions: [.readable]
        )
        self.rxCharacteristic = rx

        let service = CBMutableService(type: Self.serviceUUID, primary: true)
        service.characteristics = [tx, rx]
        pm.add(service)
    }

    fileprivate func handleDidAddService(_ pm: CBPeripheralManager, service: CBService, error: Error?) {
        if let error {
            logRadio("Erro ao adicionar serviço GATT: \(error.localizedDescription)")
            lastError = "Falha GATT Server: \(error.localizedDescription)"
            return
        }
        serviceAdded = true
        logRadio("Serviço GATT registrado com sucesso")
        startAdvertisingOn(pm)
    }

    fileprivate func handleDidStartAdvertising(_ error: Error?) {
        if let error {
            isAdvertising = false
            logRadio("Erro Advertising: \(error.localizedDescription)")
            lastError = "Falha Advertising BLE: \(error.localizedDescription)"
            return
        }
        isAdvertising = true
        logRadio("Advertising BLE ativo")
    }

    fileprivate func handleDidSubscribe(_ central: CBCentral, characteristic: CBCharacteristic) {
        guard characteristic.uuid == Self.charRXUUID else { return }
        let uuid = central.identifier
        if isAtDirectPeerCap(), subscribedCentrals[uuid] == nil {
            logRadio("Modo multi-hop (1 par): ignorando inscrição extra de \(uuid.uuidString.prefix(8))")
            return
        }
        subscribedCentrals[uuid] = central
        let mtu = max(23, min(517, central.maximumUpdateValueLength + 3))
        logRadio("Central inscrito (Peripheral): \(uuid.uuidString.prefix(8)) MTU=\(mtu)")
        applyAction(motor.peerConnected(peerID: "P-\(uuid.uuidString)", mtu: mtu))
    }

    fileprivate func handleDidUnsubscribe(_ central: CBCentral, characteristic: CBCharacteristic) {
        let uuid = central.identifier
        subscribedCentrals.removeValue(forKey: uuid)
        peripheralNotifyQueues.removeValue(forKey: uuid)
        logRadio("Central desinscrito (Peripheral): \(uuid.uuidString.prefix(8))")
        applyAction(motor.peerDisconnected(peerID: "P-\(uuid.uuidString)"))
    }

    fileprivate func handleDidReceiveWrite(_ pm: CBPeripheralManager, requests: [CBATTRequest]) {
        guard let first = requests.first else { return }
        pm.respond(to: first, withResult: .success)

        for req in requests {
            guard req.characteristic.uuid == Self.charTXUUID,
                  let data = req.value, !data.isEmpty else { continue }
            let uuid = req.central.identifier
            // Garante que MTU atualizado do Central seja refletido se ele escreveu antes/depois do subscribe.
            let mtu = max(23, min(517, req.central.maximumUpdateValueLength + 3))
            if subscribedCentrals[uuid] != nil {
                _ = motor.peerUpdateMTU(peerID: "P-\(uuid.uuidString)", mtu: mtu)
            }
            applyAction(motor.onFrameReceived(peerID: "P-\(uuid.uuidString)", frameData: data))
        }
    }

    fileprivate func handlePeripheralReadyToUpdateSubscribers() {
        drainAllPeripheralNotifications()
    }

    // MARK: - Helpers

    private func logRadio(_ msg: String) {
        let f = DateFormatter()
        f.dateFormat = "HH:mm:ss"
        let line = "\(f.string(from: Date())) [iOS-BLE] \(msg)"
        if radioLogs.count >= 200 {
            radioLogs.removeFirst()
        }
        radioLogs.append(line)
        bleLogger.info("\(msg, privacy: .public)")
    }

    private func describeCBState(_ state: CBManagerState) -> String {
        switch state {
        case .poweredOn: "Ligado"
        case .poweredOff: "Desligado"
        case .unauthorized: "Sem permissão"
        case .unsupported: "Sem suporte BLE"
        case .resetting: "Reiniciando"
        case .unknown: "Inicializando..."
        @unknown default: "Desconhecido"
        }
    }
}

/// Delegado CoreBluetooth executado em `DispatchQueue.main`, usando
/// `@preconcurrency` nas conformidades Objective-C para manter isolamento em
/// `@MainActor` sem data races no Swift 6.
@MainActor
private final class CoreBluetoothBridge: NSObject, @preconcurrency CBCentralManagerDelegate, @preconcurrency CBPeripheralDelegate, @preconcurrency CBPeripheralManagerDelegate {
    weak var owner: BleMeshController?

    init(owner: BleMeshController) {
        self.owner = owner
    }

    func centralManagerDidUpdateState(_ central: CBCentralManager) {
        owner?.handleCentralState(central)
    }

    func centralManager(
        _ central: CBCentralManager,
        didDiscover peripheral: CBPeripheral,
        advertisementData: [String: Any],
        rssi RSSI: NSNumber
    ) {
        owner?.handleDidDiscover(central, peripheral: peripheral, advertisementData: advertisementData, rssi: RSSI)
    }

    func centralManager(_ central: CBCentralManager, didConnect peripheral: CBPeripheral) {
        owner?.handleDidConnect(peripheral)
    }

    func centralManager(_ central: CBCentralManager, didFailToConnect peripheral: CBPeripheral, error: Error?) {
        owner?.handleDidFailToConnect(peripheral, error: error)
    }

    func centralManager(_ central: CBCentralManager, didDisconnectPeripheral peripheral: CBPeripheral, error: Error?) {
        owner?.handleDidDisconnect(central, peripheral: peripheral, error: error)
    }

    func peripheral(_ peripheral: CBPeripheral, didDiscoverServices error: Error?) {
        owner?.handleDidDiscoverServices(peripheral, error: error)
    }

    func peripheral(_ peripheral: CBPeripheral, didDiscoverCharacteristicsFor service: CBService, error: Error?) {
        owner?.handleDidDiscoverCharacteristics(peripheral, service: service, error: error)
    }

    func peripheral(_ peripheral: CBPeripheral, didUpdateNotificationStateFor characteristic: CBCharacteristic, error: Error?) {
        owner?.handleDidUpdateNotificationState(peripheral, characteristic: characteristic, error: error)
    }

    func peripheral(_ peripheral: CBPeripheral, didWriteValueFor characteristic: CBCharacteristic, error: Error?) {
        owner?.handleDidWriteValue(peripheral, characteristic: characteristic, error: error)
    }

    func peripheral(_ peripheral: CBPeripheral, didUpdateValueFor characteristic: CBCharacteristic, error: Error?) {
        owner?.handleDidUpdateValue(peripheral, characteristic: characteristic, error: error)
    }

    func peripheralManagerDidUpdateState(_ peripheral: CBPeripheralManager) {
        owner?.handlePeripheralState(peripheral)
    }

    func peripheralManager(_ peripheral: CBPeripheralManager, didAdd service: CBService, error: Error?) {
        owner?.handleDidAddService(peripheral, service: service, error: error)
    }

    func peripheralManagerDidStartAdvertising(_ peripheral: CBPeripheralManager, error: Error?) {
        owner?.handleDidStartAdvertising(error)
    }

    func peripheralManager(_ peripheral: CBPeripheralManager, central: CBCentral, didSubscribeTo characteristic: CBCharacteristic) {
        owner?.handleDidSubscribe(central, characteristic: characteristic)
    }

    func peripheralManager(_ peripheral: CBPeripheralManager, central: CBCentral, didUnsubscribeFrom characteristic: CBCharacteristic) {
        owner?.handleDidUnsubscribe(central, characteristic: characteristic)
    }

    func peripheralManager(_ peripheral: CBPeripheralManager, didReceiveWrite requests: [CBATTRequest]) {
        owner?.handleDidReceiveWrite(peripheral, requests: requests)
    }

    func peripheralManagerIsReady(toUpdateSubscribers peripheral: CBPeripheralManager) {
        owner?.handlePeripheralReadyToUpdateSubscribers()
    }
}
