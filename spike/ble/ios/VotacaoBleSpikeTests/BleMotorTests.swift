import Foundation
import Testing
@testable import VotacaoBleSpike

@Suite("Ponte Go BLE no iOS")
struct BleMotorTests {
    @Test("Vetores oficiais v1 passam no binário iOS")
    func vetoresV1PassamNoBinarioIOS() {
        let motor = MotorBleGo()
        let res = motor.verifyVectors()
        #expect(res.ok, "Falha nos vetores v1: \(res.error ?? "")")
        #expect((res.checks?.count ?? 0) == 5)
    }

    @Test("Mesa inicia com SQLite real, gera 20 votáveis e encerra zerando segredos")
    func mesaIniciaEEncerraComSigilo() throws {
        let motor = MotorBleGo()
        defer { _ = motor.stop() }

        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("ble-spike-test-\(UUID().uuidString)", isDirectory: true)
        let start = motor.startBoard(dataDir: dir.path)
        #expect(start.ok, "StartBoard falhou: \(start.error ?? "")")
        #expect(start.state.role == "board")
        #expect(start.state.sas?.count == 4)
        #expect(start.state.cedula?.votaveis.count == 20)
        #expect(start.state.stats.hasRoundSecrets == true)

        let close = motor.boardCloseRound()
        #expect(close.ok)
        #expect(close.state.stats.hasRoundSecrets == false)
        #expect(close.state.resultado != nil)
    }
}
