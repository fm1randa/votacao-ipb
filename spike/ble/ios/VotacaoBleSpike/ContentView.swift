import CoreImage.CIFilterBuiltins
import SwiftUI
import UIKit

private let verdeIPB = Color(red: 0x00 / 255.0, green: 0x59 / 255.0, blue: 0x41 / 255.0)
private let verdeEscuroIPB = Color(red: 0x00 / 255.0, green: 0x42 / 255.0, blue: 0x30 / 255.0)

struct ContentView: View {
    @State private var controller = BleMeshController()
    @State private var pairingURIInput = ""
    @State private var tokenInput = ""
    @State private var voteKind = 1 // 1=candidato, 2=branco, 3=nulo
    @State private var selectedVoteeID: UInt32 = 0
    @State private var qrIngestInput = ""
    @State private var aba = 0

    var body: some View {
        NavigationStack {
            Group {
                if controller.state.role == "idle" {
                    telaInicial
                } else {
                    telaAtiva
                }
            }
            .navigationTitle("Votação IPB · BLE Spike")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                if controller.state.role != "idle" {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button("Parar", role: .destructive) {
                            controller.stop()
                        }
                    }
                }
            }
        }
        .tint(verdeIPB)
    }

    // MARK: - Tela inicial (escolha de papel)

    private var telaInicial: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                VStack(alignment: .leading, spacing: 6) {
                    Text("Spike Fase 2 — BLE Mesh (v1)")
                        .font(.title3.bold())
                        .foregroundStyle(verdeEscuroIPB)
                    Text("Teste físico Android ↔ iOS 100% offline sobre o motor Go único (SQLite + E2EE X25519 + Ed25519).")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }

                VStack(spacing: 12) {
                    Button {
                        controller.startBoard()
                    } label: {
                        Label("Iniciar como Mesa (Autoridade)", systemImage: "antenna.radiowaves.left.and.right")
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 8)
                    }
                    .buttonStyle(.borderedProminent)

                    Button {
                        controller.startVoter(pairingURI: pairingURIInput)
                    } label: {
                        Label("Iniciar como Delegado / Relay", systemImage: "person.badge.shield.checkmark")
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 8)
                    }
                    .buttonStyle(.bordered)
                }

                VStack(alignment: .leading, spacing: 6) {
                    Text("URI de pareamento (opcional)")
                        .font(.caption.bold())
                        .foregroundStyle(.secondary)
                    TextField("Deixe vazio para descoberta automática via SAS", text: $pairingURIInput)
                        .textFieldStyle(.roundedBorder)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }

                Divider()

                VStack(alignment: .leading, spacing: 8) {
                    Button {
                        controller.runVectorCheck()
                    } label: {
                        Label("Executar autoteste vectors_v1.json", systemImage: "checkmark.seal")
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.bordered)

                    if let vc = controller.vectorCheck {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(vc.ok ? "Vetores v1: TODOS APROVADOS" : "Falha: \(vc.error ?? "")")
                                .font(.footnote.bold())
                                .foregroundStyle(vc.ok ? verdeIPB : .red)
                            ForEach(vc.checks ?? [], id: \.self) { item in
                                Text("• \(item)")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .padding(10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))
                    }
                }

                if let err = controller.lastError {
                    Text(err)
                        .font(.footnote)
                        .foregroundStyle(.red)
                }
            }
            .padding()
        }
    }

    // MARK: - Tela ativa

    private var telaAtiva: some View {
        VStack(spacing: 0) {
            cabecalhoStatus

            Picker("Aba", selection: $aba) {
                Text(controller.state.role == "board" ? "Mesa" : "Delegado / Relay").tag(0)
                Text("Malha & Logs (\(controller.state.peers.count))").tag(1)
            }
            .pickerStyle(.segmented)
            .padding(.horizontal)
            .padding(.vertical, 8)

            if aba == 0 {
                if controller.state.role == "board" {
                    visaoMesa
                } else {
                    visaoDelegado
                }
            } else {
                visaoMalhaELogs
            }
        }
    }

    private var cabecalhoStatus: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Text(controller.state.role == "board" ? "MESA" : "DELEGADO / RELAY")
                    .font(.caption.bold())
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(.white.opacity(0.2), in: Capsule())

                if let sas = controller.state.sas {
                    Text("SAS \(sas)")
                        .font(.caption.monospaced().bold())
                        .padding(.horizontal, 8)
                        .padding(.vertical, 3)
                        .background(.white, in: Capsule())
                        .foregroundStyle(verdeEscuroIPB)
                }

                Spacer()

                Text("\(controller.state.peers.count) par(es)")
                    .font(.caption.bold())
            }

            HStack(spacing: 12) {
                Text("Central: \(controller.centralStatusText)\(controller.isScanning ? " · scan" : "")")
                Text("Perif.: \(controller.peripheralStatusText)\(controller.isAdvertising ? " · adv" : "")")
            }
            .font(.caption2)
            .opacity(0.9)
        }
        .foregroundStyle(.white)
        .padding(12)
        .background(verdeEscuroIPB)
    }

    // MARK: - Visão Mesa

    private var visaoMesa: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                if let err = controller.lastError {
                    Text(err).font(.footnote).foregroundStyle(.red)
                }

                if let an = controller.state.anuncio {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(an.entidadeNome).font(.headline)
                        Text("\(an.cargoNome) · \(an.escrutinioNum)º escrutínio · \(an.statusLabel)")
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                        HStack {
                            Label("\(an.votaramCount) / \(an.presentesCount) votaram", systemImage: "tray.full")
                                .font(.title3.bold())
                                .foregroundStyle(verdeIPB)
                            Spacer()
                            Text("v\(an.stateVer)")
                                .font(.caption.monospaced())
                                .foregroundStyle(.secondary)
                        }
                        if an.electionStatus == 1 {
                            Text("ADR-0001: sem placar parcial enquanto o escrutínio estiver aberto.")
                                .font(.caption2)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))

                    HStack(spacing: 10) {
                        if an.electionStatus == 1 {
                            Button("Encerrar escrutínio") {
                                controller.boardCloseRound()
                            }
                            .buttonStyle(.borderedProminent)
                        } else {
                            Button("Abrir próximo escrutínio") {
                                controller.boardOpenNextRound()
                            }
                            .buttonStyle(.borderedProminent)
                        }

                        if let uri = controller.state.pairingURI {
                            Button("Copiar URI") {
                                UIPasteboard.general.string = uri
                            }
                            .buttonStyle(.bordered)
                        }
                    }
                }

                // Prova visual ADR-0013
                HStack {
                    Image(systemName: controller.state.stats.hasRoundSecrets ? "lock.open" : "lock.shield")
                    Text(controller.state.stats.hasRoundSecrets
                         ? "Segredos voláteis em RAM ativos (escrutínio aberto)"
                         : "Segredos em RAM zerados (ADR-0013)")
                        .font(.caption)
                }
                .foregroundStyle(controller.state.stats.hasRoundSecrets ? .orange : verdeIPB)

                if let res = controller.state.resultado {
                    cartaoResultado(res)
                }

                // Tokens de teste emitidos para facilitar o teste no outro celular
                if let tokens = controller.state.spikeTokens, !tokens.isEmpty {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Tokens de teste (digite no outro celular)")
                            .font(.subheadline.bold())
                        ForEach(tokens) { item in
                            HStack {
                                Text(item.token)
                                    .font(.body.monospaced().bold())
                                    .foregroundStyle(verdeEscuroIPB)
                                Text(item.nome)
                                    .font(.subheadline)
                                Spacer()
                                Button("Copiar") {
                                    UIPasteboard.general.string = item.token
                                }
                                .font(.caption)
                            }
                            .padding(.vertical, 2)
                        }
                    }
                    .padding(12)
                    .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))
                }

                // Fallback óptico QR (colar V1:...)
                VStack(alignment: .leading, spacing: 8) {
                    Text("Fallback QR Code (ingerir V1:...)")
                        .font(.subheadline.bold())
                    HStack {
                        TextField("V1:...", text: $qrIngestInput)
                            .textFieldStyle(.roundedBorder)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                        Button("Ingerir") {
                            controller.boardIngestVoteQR(qrIngestInput)
                            qrIngestInput = ""
                        }
                        .buttonStyle(.borderedProminent)
                        .disabled(qrIngestInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                    }
                }
                .padding(12)
                .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))
            }
            .padding()
        }
    }

    // MARK: - Visão Delegado / Relay

    private var visaoDelegado: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 14) {
                if let err = controller.lastError {
                    Text(err).font(.footnote).foregroundStyle(.red)
                }

                if !controller.state.paired {
                    if let pending = controller.state.pendingPairing {
                        VStack(alignment: .leading, spacing: 10) {
                            Text("Mesa descoberta via BLE!")
                                .font(.headline)
                                .foregroundStyle(verdeEscuroIPB)
                            Text(pending.entidadeNome)
                                .font(.subheadline)
                            Text("Código de conferência (SAS): \(pending.sas)")
                                .font(.title2.monospaced().bold())
                                .foregroundStyle(verdeIPB)
                            Text("Confirme se o código de 4 dígitos bate com o exibido na tela da Mesa.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                            Button("Confirmar Mesa (SAS \(pending.sas))") {
                                controller.confirmPairing()
                            }
                            .buttonStyle(.borderedProminent)
                            .frame(maxWidth: .infinity)
                        }
                        .padding(14)
                        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))
                    } else {
                        VStack(alignment: .leading, spacing: 8) {
                            ProgressView()
                            Text("Procurando Mesa ou Relay próximo via BLE...")
                                .font(.subheadline.bold())
                            Text("Mantenha o outro celular aberto na tela da Mesa ou Relay. Sem Wi-Fi nem internet.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        .padding(14)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))
                    }
                } else {
                    if let an = controller.state.anuncio {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(an.entidadeNome).font(.headline)
                            Text("\(an.cargoNome) · \(an.escrutinioNum)º escrutínio · \(an.statusLabel)")
                                .font(.subheadline)
                                .foregroundStyle(.secondary)
                            Text("Progresso na Mesa: \(an.votaramCount) / \(an.presentesCount) votaram")
                                .font(.footnote.bold())
                                .foregroundStyle(verdeIPB)
                        }
                        .padding(12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))
                    }

                    if let tracker = controller.state.voteTracker {
                        cartaoRecibo(tracker)
                    }

                    if let res = controller.state.resultado {
                        cartaoResultado(res)
                    }

                    if let ced = controller.state.cedula, controller.state.anuncio?.electionStatus == 1 {
                        VStack(alignment: .leading, spacing: 10) {
                            Text("Cédula recebida via GATT (\(ced.votaveis.count) votáveis)")
                                .font(.subheadline.bold())
                                .foregroundStyle(verdeEscuroIPB)

                            TextField("Token (4 caracteres, ex.: K7M9)", text: $tokenInput)
                                .textFieldStyle(.roundedBorder)
                                .textInputAutocapitalization(.characters)
                                .autocorrectionDisabled()
                                .font(.body.monospaced())

                            Picker("Tipo de voto", selection: $voteKind) {
                                Text("Candidato").tag(1)
                                Text("Branco").tag(2)
                                Text("Nulo").tag(3)
                            }
                            .pickerStyle(.segmented)

                            if voteKind == 1 {
                                Picker("Candidato", selection: $selectedVoteeID) {
                                    Text("Selecione...").tag(UInt32(0))
                                    ForEach(ced.votaveis) { v in
                                        Text("\(v.nome) (\(v.unidade))").tag(v.electorID)
                                    }
                                }
                                .pickerStyle(.menu)
                            }

                            Button {
                                let vid: UInt32 = voteKind == 1 ? selectedVoteeID : 0
                                controller.castVote(token: tokenInput, kind: voteKind, voteeID: vid)
                            } label: {
                                Label("Enviar Voto Cifrado (87B E2EE)", systemImage: "lock.fill")
                                    .frame(maxWidth: .infinity)
                                    .padding(.vertical, 6)
                            }
                            .buttonStyle(.borderedProminent)
                            .disabled(tokenInput.trimmingCharacters(in: .whitespacesAndNewlines).count != 4 || (voteKind == 1 && selectedVoteeID == 0))
                        }
                        .padding(12)
                        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))
                    } else if controller.state.anuncio?.electionStatus == 1 {
                        HStack(spacing: 8) {
                            ProgressView()
                            Text("Recebendo cédula fragmentada via GATT...")
                                .font(.subheadline)
                        }
                        .padding(12)
                    }
                }
            }
            .padding()
        }
    }

    private func cartaoRecibo(_ tracker: VoteTrackerSnapshot) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("Recibo do Voto")
                    .font(.subheadline.bold())
                Spacer()
                Text(tracker.statusText)
                    .font(.caption.bold())
                    .padding(.horizontal, 8)
                    .padding(.vertical, 3)
                    .background(corStatusRecibo(tracker).opacity(0.18), in: Capsule())
                    .foregroundStyle(corStatusRecibo(tracker))
            }
            HStack(spacing: 14) {
                Text("ID: \(tracker.receiptID.prefix(8))")
                Text("Tentativas: \(tracker.attempts)")
                if tracker.latencyMS >= 0 {
                    Text("Latência: \(tracker.latencyMS) ms").bold().foregroundStyle(verdeIPB)
                }
            }
            .font(.caption.monospaced())

            if !tracker.qrVote.isEmpty {
                DisclosureGroup("Fallback QR Code (V1:...)") {
                    VStack(spacing: 8) {
                        if let img = gerarQRCode(tracker.qrVote) {
                            Image(uiImage: img)
                                .interpolation(.none)
                                .resizable()
                                .scaledToFit()
                                .frame(width: 180, height: 180)
                        }
                        Text(tracker.qrVote)
                            .font(.caption2.monospaced())
                            .textSelection(.enabled)
                        Button("Copiar string V1:") {
                            UIPasteboard.general.string = tracker.qrVote
                        }
                        .font(.caption)
                    }
                    .padding(.top, 6)
                }
                .font(.caption)
            }
        }
        .padding(12)
        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))
    }

    private func cartaoResultado(_ res: ResultadoSnapshot) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Resultado Assinado · \(res.cargoNome) (\(res.escrutinioNum)º escr.)")
                .font(.subheadline.bold())
                .foregroundStyle(verdeEscuroIPB)
            Text("Depositados: \(res.depositados) · Maioria: \(res.limiar) · Brancos: \(res.brancos) · Nulos: \(res.nulos)")
                .font(.caption)
                .foregroundStyle(.secondary)
            ForEach(res.linhas) { linha in
                HStack {
                    Text(linha.nome)
                        .font(.subheadline)
                        .bold(linha.electorID == res.eleitoID)
                    if linha.electorID == res.eleitoID {
                        Text("ELEITO")
                            .font(.caption2.bold())
                            .padding(.horizontal, 6)
                            .padding(.vertical, 2)
                            .background(verdeIPB, in: Capsule())
                            .foregroundStyle(.white)
                    }
                    Spacer()
                    Text("\(linha.votos) voto(s)")
                        .font(.subheadline.monospaced())
                }
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 12))
    }

    // MARK: - Visão Malha & Logs

    private var visaoMalhaELogs: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                let st = controller.state.stats
                VStack(alignment: .leading, spacing: 4) {
                    Text("Telemetria BLE").font(.subheadline.bold())
                    Text("Pacotes RX: \(st.packetsRX) · TX: \(st.packetsTX) · Relay: \(st.packetsRelayed)")
                        .font(.caption.monospaced())
                    Text("Frames GATT RX: \(st.framesRX) · TX: \(st.framesTX) · Erros: \(st.errors)")
                        .font(.caption.monospaced())
                }
                .padding(10)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))

                VStack(alignment: .leading, spacing: 6) {
                    Text("Pares GATT conectados (\(controller.state.peers.count))")
                        .font(.subheadline.bold())
                    if controller.state.peers.isEmpty {
                        Text("Nenhum par conectado ainda.")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    } else {
                        ForEach(controller.state.peers) { p in
                            HStack {
                                Text(String(p.peerID.prefix(12)))
                                    .font(.caption.monospaced().bold())
                                Spacer()
                                Text("MTU \(p.mtu) · RX \(p.framesRX) · TX \(p.framesTX)")
                                    .font(.caption2.monospaced())
                                    .foregroundStyle(.secondary)
                            }
                        }
                    }
                }
                .padding(10)
                .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))

                HStack {
                    Text("Logs").font(.subheadline.bold())
                    Spacer()
                    Button("Vetores v1") { controller.runVectorCheck() }
                        .font(.caption)
                    Button("Copiar") {
                        UIPasteboard.general.string = controller.allLogsText()
                    }
                    .font(.caption)
                }

                Text(controller.allLogsText())
                    .font(.caption2.monospaced())
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .textSelection(.enabled)
                    .padding(10)
                    .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))
            }
            .padding()
        }
    }

    private func corStatusRecibo(_ tracker: VoteTrackerSnapshot) -> Color {
        if tracker.pending { return .orange }
        return tracker.statusCode == 0 ? verdeIPB : .red
    }

    private func gerarQRCode(_ texto: String) -> UIImage? {
        let context = CIContext()
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(texto.utf8)
        filter.correctionLevel = "M"
        guard let output = filter.outputImage else { return nil }
        let scaled = output.transformed(by: CGAffineTransform(scaleX: 8, y: 8))
        guard let cg = context.createCGImage(scaled, from: scaled.extent) else { return nil }
        return UIImage(cgImage: cg)
    }
}
