import Foundation
import Testing
@testable import VotacaoIPB

@Suite("Motor Go BLE no iOS (v2)")
struct BleMotorTests {
    @Test("Vetores oficiais v1 passam no binário iOS")
    func vetoresV1PassamNoBinarioIOS() {
        let motor = MotorBleGo()
        let res = motor.verifyVectors()
        #expect(res.ok, "Falha nos vetores v1: \(res.error ?? "")")
        #expect((res.checks?.count ?? 0) == 8) // 5 originais + 3 da Solicitação de acesso (#29, #30)
    }

    @Test("Ciclo real de Eleição (criar, cadastrar, credenciar, reabrir preservando código, encerrar)")
    func cicloRealDeEleicaoComPersistencia() {
        let motor = MotorBleGo()
        defer { _ = motor.stop() }

        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("ble-v2-test-\(UUID().uuidString)", isDirectory: true).path

        let created = motor.dispatch([
            "cmd": "create_election",
            "data_dir": dir,
            "ambito": "local",
            "sociedade": "UMP",
            "nome": "UMP Central",
            "ano": 2026,
        ])
        #expect(created.ok, "create_election falhou: \(created.error ?? "")")
        let sasOriginal = created.state.sas
        let arquivo = created.state.board?.congress.arquivo ?? ""
        #expect(sasOriginal?.count == 4)
        #expect(!arquivo.isEmpty)
        #expect(created.state.board?.termos.evento == "Plenária")

        // Cadastra 6 sócios e credencia 5 (>50% quórum)
        for nome in ["Ana", "Bruno", "Caio", "Dora", "Elias", "Fernanda"] {
            let add = motor.dispatch([
                "cmd": "board_add_elector",
                "nome": nome,
                "local_nome": "",
                "nato": false,
                "nascimento": "1999-05-10",
            ])
            #expect(add.ok)
        }
        let electors = motor.getState().board?.electors ?? []
        #expect(electors.count == 6)
        for e in electors.prefix(5) {
            let cred = motor.dispatch(["cmd": "board_credenciar", "elector_id": e.id])
            #expect(cred.ok)
            #expect(cred.issuedToken?.count == 4)
        }

        // Reabre a mesma eleição e confirma preservação do código SAS
        let reopened = motor.dispatch(["cmd": "open_election", "data_dir": dir, "file": arquivo])
        #expect(reopened.ok)
        #expect(reopened.state.sas == sasOriginal)

        let ab = motor.dispatch(["cmd": "board_declarar_abertura"])
        #expect(ab.ok)
        #expect(ab.state.board?.congress.aberturaDeclarada == true)

        // Ativa e desativa servidor HTTP da rede local sobre o mesmo banco
        let lanOn = motor.dispatch(["cmd": "lan_start", "addr": "127.0.0.1:0", "host": "127.0.0.1"])
        #expect(lanOn.ok, "lan_start falhou: \(lanOn.error ?? "")")
        #expect(lanOn.state.lan?.running == true)
        #expect(lanOn.state.lan?.pin.count == 4)
        #expect(lanOn.state.lan?.screenURL.hasSuffix("/screen") == true)

        let lanOff = motor.dispatch(["cmd": "lan_stop"])
        #expect(lanOff.ok)
        #expect(lanOff.state.lan?.running == false)
    }
}
