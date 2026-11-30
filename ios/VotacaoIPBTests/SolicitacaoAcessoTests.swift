import Foundation
import Testing
@testable import VotacaoIPB

@Suite("Solicitação de acesso — regras da tela do Delegado")
struct SolicitacaoAcessoTests {
    private let rol = [
        VotavelSnapshot(electorID: 1, nome: "Ana Souza", unidade: "UMP Central"),
        VotavelSnapshot(electorID: 2, nome: "Bruno Lima", unidade: "UMP Irajá"),
        VotavelSnapshot(electorID: 3, nome: "José Ávila", unidade: "UMP Central"),
    ]

    @Test("Busca no rol encontra pelo nome ou pela UMP Local, sem acento e sem caixa")
    func buscaNoRolPorNomeOuUnidade() {
        #expect(SolicitacaoAcesso.filtrarRol(rol, busca: "").map(\.electorID) == [1, 2, 3])
        #expect(SolicitacaoAcesso.filtrarRol(rol, busca: "bruno").map(\.electorID) == [2])
        #expect(SolicitacaoAcesso.filtrarRol(rol, busca: "central").map(\.electorID) == [1, 3])
        #expect(SolicitacaoAcesso.filtrarRol(rol, busca: "jose avila").map(\.electorID) == [3])
    }

    @Test("Fora do rol no Âmbito local basta o nome")
    func foraDoRolLocalBastaONome() {
        #expect(SolicitacaoAcesso.erroForaDoRol(nome: "  ", unidade: "", nato: false, pedeUnidade: false) == "Informe o seu nome.")
        #expect(SolicitacaoAcesso.erroForaDoRol(nome: "Caio", unidade: "", nato: false, pedeUnidade: false) == nil)
    }

    @Test("Fora do rol nos Âmbitos federados exige a UMP Local, salvo Nato")
    func foraDoRolFederadoExigeUnidadeSalvoNato() {
        #expect(SolicitacaoAcesso.erroForaDoRol(nome: "Caio", unidade: " ", nato: false, pedeUnidade: true) == "Informe a sua UMP Local ou marque Nato.")
        #expect(SolicitacaoAcesso.erroForaDoRol(nome: "Caio", unidade: "UMP Ramos", nato: false, pedeUnidade: true) == nil)
        #expect(SolicitacaoAcesso.erroForaDoRol(nome: "Caio", unidade: "", nato: true, pedeUnidade: true) == nil)
    }

    @Test("Cada status da Solicitação tem um aviso; só recusada e inválida deixam pedir de novo")
    func avisoPorStatus() {
        let pendente = SolicitacaoAcesso.aviso(status: "pendente")
        #expect(pendente.titulo == "Aguardando a Mesa")
        #expect(pendente.aguardando)
        #expect(!pendente.podePedirDeNovo)

        #expect(SolicitacaoAcesso.aviso(status: "enviando").aguardando)

        let recusada = SolicitacaoAcesso.aviso(status: "recusada")
        #expect(recusada.titulo == "Solicitação recusada")
        #expect(recusada.podePedirDeNovo)
        #expect(!recusada.aguardando)

        #expect(SolicitacaoAcesso.aviso(status: "invalida").podePedirDeNovo)
        #expect(SolicitacaoAcesso.aviso(status: "duplicada").titulo == "Este nome já pediu acesso")
        #expect(!SolicitacaoAcesso.aviso(status: "duplicada").podePedirDeNovo)
        #expect(SolicitacaoAcesso.aviso(status: "fechada").titulo == "A Mesa não está recebendo Solicitações")
        #expect(SolicitacaoAcesso.aviso(status: "encerrada").titulo == "Eleição encerrada")
    }
}

@Suite("Solicitação de acesso — motor Go pelo Dispatch")
struct SolicitacaoAcessoMotorTests {
    @Test("Mesa vê o interruptor, a fila, os alertas e o resumo; fecha e reabre o recebimento")
    func mesaInterruptorEFila() {
        let motor = MotorBleGo()
        defer { _ = motor.stop() }
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("sol-test-\(UUID().uuidString)", isDirectory: true).path

        let created = motor.dispatch([
            "cmd": "create_election", "data_dir": dir,
            "ambito": "federacao", "sociedade": "UMP", "nome": "Federação Teste", "ano": 2026,
        ])
        #expect(created.ok, "create_election falhou: \(created.error ?? "")")
        let board = created.state.board
        #expect(board?.solicitacoesAbertas == true)
        #expect(board?.solicitacoes.isEmpty == true)
        #expect(board?.alertasSolicitacao.isEmpty == true)
        #expect(board?.resumoSolicitacoes.pendentes == 0)

        let fechado = motor.dispatch(["cmd": "board_definir_recebimento_solicitacoes", "aberto": false])
        #expect(fechado.ok)
        #expect(fechado.state.board?.solicitacoesAbertas == false)

        let aberto = motor.dispatch(["cmd": "board_definir_recebimento_solicitacoes", "aberto": true])
        #expect(aberto.state.board?.solicitacoesAbertas == true)

        let recusa = motor.dispatch(["cmd": "board_recusar_solicitacao", "solicitacao_id": 999])
        #expect(!recusa.ok)
    }

    @Test("Aprovar pela fila credencia; credenciar o mesmo nome na Mesa devolve o conflito para reemitir o Token")
    func aprovarEConflitoNoCredenciamento() async throws {
        let motor = MotorBleGo()
        defer { _ = motor.stop() }
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("sol-conf-\(UUID().uuidString)", isDirectory: true).path
        #expect(motor.dispatch([
            "cmd": "create_election", "data_dir": dir,
            "ambito": "local", "sociedade": "UMP", "nome": "UMP Central", "ano": 2026,
        ]).ok)
        #expect(motor.dispatch([
            "cmd": "board_add_elector", "nome": "Lucas", "local_nome": "", "nato": false, "nascimento": "",
        ]).ok)
        let lucas = try #require(motor.getState().board?.electors.first)

        // O pedido chega pela Rede local (mesma fila única da Mesa).
        let lan = motor.dispatch(["cmd": "lan_start", "addr": "127.0.0.1:0", "host": "127.0.0.1"])
        let base = try #require(lan.state.lan?.url)
        var req = URLRequest(url: try #require(URL(string: base + "/delegado/solicitar")))
        req.httpMethod = "POST"
        req.setValue("application/x-www-form-urlencoded", forHTTPHeaderField: "Content-Type")
        req.httpBody = Data("elector_id=\(lucas.id)".utf8)
        _ = try await URLSession.shared.data(for: req)

        let fila = motor.getState().board?.solicitacoes ?? []
        #expect(fila.count == 1)
        let sol = try #require(fila.first)
        #expect(sol.nome == "Lucas")
        #expect(sol.noRol)

        let aprovada = motor.dispatch(["cmd": "board_aprovar_solicitacao", "solicitacao_id": sol.id])
        #expect(aprovada.ok, "aprovar falhou: \(aprovada.error ?? "")")
        #expect(aprovada.state.board?.solicitacoes.isEmpty == true)
        let credenciado = aprovada.state.board?.electors.first { $0.id == lucas.id }
        #expect(credenciado?.credenciado == true)
        #expect(credenciado?.credenciadoPorSolicitacaoEm?.isEmpty == false)

        let conflito = motor.dispatch(["cmd": "board_credenciar", "elector_id": lucas.id])
        #expect(!conflito.ok)
        #expect(conflito.conflito?.nome == "Lucas")
        #expect(conflito.conflito?.electorID == lucas.id)

        let reemitido = motor.dispatch(["cmd": "board_reemitir_token"])
        #expect(reemitido.issuedToken?.count == 4)
        _ = motor.dispatch(["cmd": "lan_stop"])
    }
}

@Suite("Solicitação de acesso — horário na fila")
struct SolicitacaoHorarioTests {
    @Test("Mostra só HH:MM do instante do pedido")
    func horarioCurto() {
        #expect(SolicitacaoAcesso.horario("2026-11-30 19:00:52") == "19:00")
        #expect(SolicitacaoAcesso.horario("19:00") == "19:00")
    }
}

@Suite("Solicitação de acesso — sobrevive a reabrir o app")
struct SolicitacaoGuardadaTests {
    private func sol(_ status: String, salva: String? = nil) -> SolicitacaoSnapshot {
        SolicitacaoSnapshot(electorID: 7, nome: "Lucas", foraDoRol: false, status: status, token: nil, attempts: 1, salva: salva)
    }
    private let guardada = SolicitacaoGuardada(salva: "ABC", pairingURI: "votacao://x", nome: "Lucas")

    @Test("Pedido em andamento é guardado com a URI de pareamento")
    func guardaPedidoEmAndamento() {
        let acao = SolicitacaoAcesso.sincronizarGuardada(
            solicitacao: sol("pendente", salva: "XYZ"), pairingURI: "votacao://x", guardada: nil, jaTentouRestaurar: false
        )
        #expect(acao == .guardar(SolicitacaoGuardada(salva: "XYZ", pairingURI: "votacao://x", nome: "Lucas")))
    }

    @Test("Depois de parear de novo, sem pedido na sessão, restaura o guardado uma vez")
    func restauraUmaVez() {
        #expect(SolicitacaoAcesso.sincronizarGuardada(
            solicitacao: nil, pairingURI: "votacao://x", guardada: guardada, jaTentouRestaurar: false
        ) == .restaurar("ABC"))
        #expect(SolicitacaoAcesso.sincronizarGuardada(
            solicitacao: nil, pairingURI: "votacao://x", guardada: guardada, jaTentouRestaurar: true
        ) == .nada)
    }

    @Test("Pedido decidido (aprovada com Token, recusada…) apaga o guardado")
    func decididoApaga() {
        #expect(SolicitacaoAcesso.sincronizarGuardada(
            solicitacao: sol("recusada"), pairingURI: "votacao://x", guardada: guardada, jaTentouRestaurar: true
        ) == .limpar)
        #expect(SolicitacaoAcesso.sincronizarGuardada(
            solicitacao: sol("aprovada"), pairingURI: "votacao://x", guardada: guardada, jaTentouRestaurar: true
        ) == .limpar)
    }
}
