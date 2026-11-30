import CoreImage.CIFilterBuiltins
import SwiftUI
import UIKit

private let verdeIPB = Color(red: 0x0D / 255.0, green: 0x51 / 255.0, blue: 0x31 / 255.0)
private let verdeSuave = Color(red: 0xE8 / 255.0, green: 0xF3 / 255.0, blue: 0xED / 255.0)
private let fundoPagina = Color(red: 0xF4 / 255.0, green: 0xF7 / 255.0, blue: 0xF5 / 255.0)

private enum EscolhaVoto: Equatable {
    case candidato(VotavelSnapshot)
    case branco
    case nulo

    var titulo: String {
        switch self {
        case .candidato(let v): v.nome
        case .branco: "Voto em branco"
        case .nulo: "Anular voto"
        }
    }

    var subtitulo: String? {
        switch self {
        case .candidato(let v): v.unidade.isEmpty ? nil : v.unidade
        case .branco, .nulo: nil
        }
    }

    var kind: Int {
        switch self {
        case .candidato: 1
        case .branco: 2
        case .nulo: 3
        }
    }

    var voteeID: UInt32 {
        switch self {
        case .candidato(let v): v.electorID
        case .branco, .nulo: 0
        }
    }
}

struct ContentView: View {
    @State private var controller = BleMeshController()

    // Fluxo simples do Delegado (espelha delegado.html + vote.html)
    @State private var tokenDigitado = ""
    @State private var tokenSalvo = ""
    @State private var buscaNome = ""
    @State private var escolhaAtual: EscolhaVoto?
    @State private var confirmandoVoto = false
    @State private var confirmarSaida = false

    // Painel técnico recolhido (só para diagnóstico e multi-hop)
    @State private var mostrarDetalhesTecnicos = false
    @State private var pairingURIInput = ""
    @State private var qrIngestInput = ""

    var body: some View {
        NavigationStack {
            ZStack {
                fundoPagina.ignoresSafeArea()
                if controller.state.role == "idle" {
                    telaInicial
                } else if controller.state.role == "board" {
                    telaMesa
                } else {
                    telaDelegado
                }
            }
            .navigationBarHidden(true)
        }
        .tint(verdeIPB)
        .sheet(isPresented: $mostrarDetalhesTecnicos) {
            painelDetalhesTecnicos
        }
        .confirmationDialog(
            "Sair da eleição?",
            isPresented: $confirmarSaida,
            titleVisibility: .visible
        ) {
            Button("Sim, sair", role: .destructive) {
                sairSessao()
            }
            Button("Continuar na eleição", role: .cancel) {}
        } message: {
            Text("Para entrar de novo e votar nos próximos escrutínios, você vai precisar digitar o seu token outra vez.")
        }
    }

    private func sairSessao() {
        controller.stop()
        tokenDigitado = ""
        tokenSalvo = ""
        buscaNome = ""
        escolhaAtual = nil
        confirmandoVoto = false
    }

    // MARK: - Cabeçalho com marca IPB

    private var marcaIPB: some View {
        VStack(spacing: 8) {
            Image("logo_ipb")
                .resizable()
                .scaledToFit()
                .frame(height: 52)
        }
        .frame(maxWidth: .infinity)
        .padding(.top, 12)
    }

    // MARK: - Tela Inicial

    private var telaInicial: some View {
        ScrollView {
            VStack(spacing: 20) {
                marcaIPB

                VStack(spacing: 6) {
                    Text("Votação IPB")
                        .font(.title.bold())
                        .foregroundStyle(verdeIPB)
                    Text("Votação por escrutínio secreto,\nsem precisar de internet.")
                        .font(.body)
                        .multilineTextAlignment(.center)
                        .foregroundStyle(.secondary)
                }

                VStack(spacing: 12) {
                    Button {
                        controller.startVoter(pairingURI: "")
                    } label: {
                        Text("Entrar para votar")
                            .font(.headline)
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 14)
                    }
                    .buttonStyle(.borderedProminent)

                    Button {
                        controller.startBoard()
                    } label: {
                        Text("Abrir eleição (Mesa)")
                            .font(.subheadline.weight(.semibold))
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 12)
                    }
                    .buttonStyle(.bordered)
                }
                .padding(18)
                .background(.white, in: RoundedRectangle(cornerRadius: 16))
                .shadow(color: .black.opacity(0.05), radius: 8, y: 2)

                if let err = controller.lastError {
                    Text(err)
                        .font(.footnote)
                        .foregroundStyle(.red)
                        .multilineTextAlignment(.center)
                }

                Spacer(minLength: 24)

                Button("Detalhes técnicos") {
                    mostrarDetalhesTecnicos = true
                }
                .font(.footnote)
                .foregroundStyle(.secondary)
            }
            .padding(20)
        }
    }

    // MARK: - Fluxo do Delegado

    private var telaDelegado: some View {
        ScrollView {
            VStack(spacing: 16) {
                marcaIPB

                if let an = controller.state.anuncio {
                    VStack(spacing: 4) {
                        Text(an.entidadeNome.uppercased())
                            .font(.caption.bold())
                            .tracking(1)
                            .foregroundStyle(.secondary)
                        Text("Área do Delegado")
                            .font(.title2.bold())
                            .foregroundStyle(verdeIPB)
                    }
                } else {
                    Text("Entrar na eleição")
                        .font(.title2.bold())
                        .foregroundStyle(verdeIPB)
                }

                if !controller.state.paired {
                    cartaoProcurandoOuConfirmandoMesa
                } else if tokenSalvo.isEmpty {
                    cartaoDigitarToken
                } else {
                    conteudoVotacaoDelegado
                }

                HStack(spacing: 20) {
                    Button("Sair") {
                        confirmarSaida = true
                    }
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(.secondary)

                    Button("Detalhes técnicos") {
                        mostrarDetalhesTecnicos = true
                    }
                    .font(.footnote)
                    .foregroundStyle(.secondary.opacity(0.8))
                }
                .padding(.top, 8)
            }
            .padding(20)
        }
    }

    private var cartaoProcurandoOuConfirmandoMesa: some View {
        VStack(spacing: 14) {
            if let pending = controller.state.pendingPairing {
                Text(pending.entidadeNome)
                    .font(.headline)
                    .multilineTextAlignment(.center)
                Text("Confira com a Mesa o código da eleição:")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                Text(pending.sas)
                    .font(.system(size: 40, weight: .bold, design: .monospaced))
                    .tracking(6)
                    .foregroundStyle(verdeIPB)
                    .padding(.vertical, 6)
                    .padding(.horizontal, 24)
                    .background(verdeSuave, in: RoundedRectangle(cornerRadius: 12))
                Button {
                    controller.confirmPairing()
                } label: {
                    Text("Entrar na eleição")
                        .font(.headline)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 12)
                }
                .buttonStyle(.borderedProminent)
            } else {
                ProgressView()
                    .scaleEffect(1.2)
                    .padding(.top, 8)
                Text("Procurando a eleição por perto…")
                    .font(.headline)
                    .multilineTextAlignment(.center)
                Text("Mantenha o Bluetooth ligado e aguarde alguns segundos.")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            }
        }
        .padding(22)
        .frame(maxWidth: .infinity)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
    }

    private var cartaoDigitarToken: some View {
        VStack(spacing: 14) {
            Text("Digite o seu token")
                .font(.headline)
            Text("Use o código de 4 caracteres entregue no credenciamento.")
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)

            TextField("Ex.: K7M9", text: $tokenDigitado)
                .font(.system(size: 28, weight: .bold, design: .monospaced))
                .multilineTextAlignment(.center)
                .textInputAutocapitalization(.characters)
                .autocorrectionDisabled()
                .padding(.vertical, 12)
                .background(fundoPagina, in: RoundedRectangle(cornerRadius: 12))
                .onChange(of: tokenDigitado) { _, novo in
                    let filtrado = String(novo.uppercased().filter { $0.isLetter || $0.isNumber }.prefix(4))
                    if filtrado != novo { tokenDigitado = filtrado }
                }

            Button {
                tokenSalvo = tokenDigitado.trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
            } label: {
                Text("Continuar")
                    .font(.headline)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 12)
            }
            .buttonStyle(.borderedProminent)
            .disabled(tokenDigitado.count != 4)
        }
        .padding(22)
        .frame(maxWidth: .infinity)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
    }

    @ViewBuilder
    private var conteudoVotacaoDelegado: some View {
        let an = controller.state.anuncio
        let ced = controller.state.cedula
        let tracker = controller.state.voteTracker
        let votouNesteEscrutinio = tracker != nil && an != nil && tracker?.roundID == an?.roundID

        if let an, an.electionStatus == 1 {
            if let tr = tracker, votouNesteEscrutinio {
                cartaoStatusDoVoto(tr, cargo: an.cargoNome, escrutinio: an.escrutinioNum)
            } else if let ced {
                if confirmandoVoto, let esc = escolhaAtual {
                    cartaoConfirmacaoVoto(escolha: esc, cargo: an.cargoNome, escrutinio: an.escrutinioNum)
                } else {
                    cartaoCedulaVotacao(ced: ced, escrutinio: an.escrutinioNum)
                }
            } else {
                VStack(spacing: 10) {
                    ProgressView()
                    Text("Carregando lista de nomes…")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
                .padding(24)
                .frame(maxWidth: .infinity)
                .background(.white, in: RoundedRectangle(cornerRadius: 16))
            }
        } else {
            VStack(spacing: 10) {
                HStack {
                    Text("Nenhuma votação aberta no momento.")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Circle().fill(Color.gray.opacity(0.4)).frame(width: 10, height: 10)
                }
                Text("Aguarde a Mesa abrir o próximo escrutínio.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .padding(18)
            .background(.white, in: RoundedRectangle(cornerRadius: 16))
            .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
        }

        if let res = controller.state.resultado {
            cartaoResultado(res)
        }
    }

    private func cartaoCedulaVotacao(ced: CedulaSnapshot, escrutinio: UInt8) -> some View {
        let filtrados = ced.votaveis.filter { v in
            let q = buscaNome.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if q.isEmpty { return true }
            return v.nome.lowercased().contains(q) || v.unidade.lowercased().contains(q)
        }

        return VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .top) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Escrutínio \(escrutinio)")
                        .font(.caption.bold())
                        .foregroundStyle(.secondary)
                    Text(ced.cargoNome)
                        .font(.title2.bold())
                        .foregroundStyle(verdeIPB)
                }
                Spacer()
                HStack(spacing: 6) {
                    Circle().fill(verdeIPB).frame(width: 9, height: 9)
                    Text("Aberta")
                        .font(.caption.bold())
                        .foregroundStyle(verdeIPB)
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 5)
                .background(verdeSuave, in: Capsule())
            }

            TextField("Buscar nome…", text: $buscaNome)
                .padding(10)
                .background(fundoPagina, in: RoundedRectangle(cornerRadius: 10))

            VStack(spacing: 8) {
                ForEach(filtrados) { v in
                    linhaOpcaoVoto(.candidato(v))
                }
                Divider().padding(.vertical, 4)
                linhaOpcaoVoto(.branco)
                linhaOpcaoVoto(.nulo)
            }

            Button {
                confirmandoVoto = true
            } label: {
                Text("Votar")
                    .font(.headline)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 13)
            }
            .buttonStyle(.borderedProminent)
            .disabled(escolhaAtual == nil)
        }
        .padding(18)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
    }

    private func linhaOpcaoVoto(_ opcao: EscolhaVoto) -> some View {
        let selecionado = escolhaAtual == opcao
        return Button {
            escolhaAtual = opcao
        } label: {
            HStack(spacing: 12) {
                Image(systemName: selecionado ? "checkmark.circle.fill" : "circle")
                    .font(.title3)
                    .foregroundStyle(selecionado ? verdeIPB : .secondary.opacity(0.5))
                VStack(alignment: .leading, spacing: 2) {
                    Text(opcao.titulo)
                        .font(.body.weight(selecionado ? .semibold : .regular))
                        .foregroundStyle(.primary)
                    if let sub = opcao.subtitulo {
                        Text(sub)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                Spacer()
            }
            .padding(12)
            .background(selecionado ? verdeSuave : fundoPagina, in: RoundedRectangle(cornerRadius: 10))
            .overlay(
                RoundedRectangle(cornerRadius: 10)
                    .stroke(selecionado ? verdeIPB : Color.clear, lineWidth: 1.5)
            )
        }
        .buttonStyle(.plain)
    }

    private func cartaoConfirmacaoVoto(escolha: EscolhaVoto, cargo: String, escrutinio: UInt8) -> some View {
        VStack(spacing: 16) {
            Text("CONFIRA ANTES DE CONFIRMAR")
                .font(.caption.bold())
                .tracking(1)
                .foregroundStyle(.secondary)

            Text("\(cargo) · \(escrutinio)º escrutínio")
                .font(.subheadline)
                .foregroundStyle(.secondary)

            VStack(spacing: 4) {
                Text("Você está votando em")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                Text(escolha.titulo)
                    .font(.title2.bold())
                    .foregroundStyle(verdeIPB)
                    .multilineTextAlignment(.center)
                if let sub = escolha.subtitulo {
                    Text(sub)
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                }
            }
            .padding(.vertical, 10)

            Button {
                controller.castVote(token: tokenSalvo, kind: escolha.kind, voteeID: escolha.voteeID)
                confirmandoVoto = false
            } label: {
                Text("Confirmar voto")
                    .font(.headline)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 13)
            }
            .buttonStyle(.borderedProminent)

            Button {
                confirmandoVoto = false
            } label: {
                Text("Voltar e mudar")
                    .font(.subheadline.weight(.semibold))
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 10)
            }
            .buttonStyle(.bordered)
        }
        .padding(22)
        .frame(maxWidth: .infinity)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
    }

    private func cartaoStatusDoVoto(_ tr: VoteTrackerSnapshot, cargo: String, escrutinio: UInt8) -> some View {
        VStack(spacing: 14) {
            if tr.pending {
                ProgressView().scaleEffect(1.2)
                Text("Enviando seu voto com sigilo…")
                    .font(.headline)
                Text("Não feche o aplicativo até aparecer a confirmação.")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            } else if tr.statusCode == 0 {
                Image(systemName: "checkmark.circle.fill")
                    .font(.system(size: 46))
                    .foregroundStyle(verdeIPB)
                Text("Você já votou! Obrigado.")
                    .font(.title3.bold())
                    .foregroundStyle(verdeIPB)
                Text("\(cargo) · \(escrutinio)º escrutínio")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                Text("Seu voto foi registrado em sigilo. Aguarde a Mesa anunciar o resultado ou abrir o próximo cargo.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
            } else {
                Image(systemName: "exclamationmark.triangle.fill")
                    .font(.system(size: 40))
                    .foregroundStyle(.orange)
                Text(mensagemHumanaRecibo(tr.statusCode))
                    .font(.headline)
                    .multilineTextAlignment(.center)
                if tr.statusCode == 1 {
                    Button("Trocar token") {
                        tokenSalvo = ""
                        tokenDigitado = ""
                        escolhaAtual = nil
                    }
                    .buttonStyle(.borderedProminent)
                }
            }
        }
        .padding(22)
        .frame(maxWidth: .infinity)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
    }

    // MARK: - Fluxo da Mesa

    private var telaMesa: some View {
        ScrollView {
            VStack(spacing: 16) {
                marcaIPB

                VStack(spacing: 4) {
                    Text((controller.state.anuncio?.entidadeNome ?? "Eleição").uppercased())
                        .font(.caption.bold())
                        .tracking(1)
                        .foregroundStyle(.secondary)
                    Text("Mesa da Eleição")
                        .font(.title2.bold())
                        .foregroundStyle(verdeIPB)
                }

                // Código visual para os delegados conferirem ao entrar
                if let sas = controller.state.sas {
                    VStack(spacing: 6) {
                        Text("Código da eleição (informe aos delegados)")
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                        Text(sas)
                            .font(.system(size: 42, weight: .bold, design: .monospaced))
                            .tracking(6)
                            .foregroundStyle(verdeIPB)
                    }
                    .padding(18)
                    .frame(maxWidth: .infinity)
                    .background(.white, in: RoundedRectangle(cornerRadius: 16))
                    .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
                }

                if let an = controller.state.anuncio {
                    VStack(alignment: .leading, spacing: 12) {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text("Escrutínio \(an.escrutinioNum)")
                                    .font(.caption.bold())
                                    .foregroundStyle(.secondary)
                                Text(an.cargoNome)
                                    .font(.title2.bold())
                                    .foregroundStyle(verdeIPB)
                            }
                            Spacer()
                            Text(an.electionStatus == 1 ? "Aberta" : "Encerrada")
                                .font(.caption.bold())
                                .padding(.horizontal, 10)
                                .padding(.vertical, 5)
                                .background(an.electionStatus == 1 ? verdeSuave : fundoPagina, in: Capsule())
                                .foregroundStyle(an.electionStatus == 1 ? verdeIPB : .secondary)
                        }

                        Text("\(an.votaramCount) de \(an.presentesCount) votaram")
                            .font(.title3.bold())
                            .foregroundStyle(.primary)

                        if an.electionStatus == 1 {
                            Text("Por sigilo do escrutínio, o placar só aparece após encerrar.")
                                .font(.caption)
                                .foregroundStyle(.secondary)

                            Button {
                                controller.boardCloseRound()
                            } label: {
                                Text("Encerrar votação e apurar")
                                    .font(.headline)
                                    .frame(maxWidth: .infinity)
                                    .padding(.vertical, 12)
                            }
                            .buttonStyle(.borderedProminent)
                        } else {
                            Button {
                                controller.boardOpenNextRound()
                            } label: {
                                Text("Abrir próximo escrutínio")
                                    .font(.headline)
                                    .frame(maxWidth: .infinity)
                                    .padding(.vertical, 12)
                            }
                            .buttonStyle(.borderedProminent)
                        }
                    }
                    .padding(18)
                    .background(.white, in: RoundedRectangle(cornerRadius: 16))
                    .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
                }

                if let res = controller.state.resultado {
                    cartaoResultado(res)
                }

                if let tokens = controller.state.spikeTokens, !tokens.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        Text("Tokens de credenciamento")
                            .font(.headline)
                            .foregroundStyle(verdeIPB)
                        Text("Entregue um código diferente para cada celular testar o voto:")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                        ForEach(tokens) { item in
                            HStack {
                                Text(item.token)
                                    .font(.body.monospaced().bold())
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 4)
                                    .background(verdeSuave, in: RoundedRectangle(cornerRadius: 6))
                                    .foregroundStyle(verdeIPB)
                                Text(item.nome)
                                    .font(.subheadline)
                                Spacer()
                                Button("Copiar") {
                                    UIPasteboard.general.string = item.token
                                }
                                .font(.caption.bold())
                            }
                            .padding(.vertical, 2)
                        }
                    }
                    .padding(18)
                    .background(.white, in: RoundedRectangle(cornerRadius: 16))
                    .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
                }

                HStack(spacing: 20) {
                    Button("Encerrar sessão", role: .destructive) {
                        sairSessao()
                    }
                    .font(.subheadline.weight(.medium))

                    Button("Detalhes técnicos") {
                        mostrarDetalhesTecnicos = true
                    }
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                }
                .padding(.top, 8)
            }
            .padding(20)
        }
    }

    // MARK: - Cartão de Resultado (compartilhado Mesa e Delegado)

    private func cartaoResultado(_ res: ResultadoSnapshot) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Resultado · \(res.cargoNome)")
                .font(.headline)
                .foregroundStyle(verdeIPB)
            Text("\(res.escrutinioNum)º escrutínio · Depositados: \(res.depositados) · Maioria: \(res.limiar)")
                .font(.caption)
                .foregroundStyle(.secondary)

            ForEach(res.linhas) { linha in
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(linha.nome)
                                .font(.body.weight(linha.electorID == res.eleitoID ? .bold : .regular))
                            if linha.electorID == res.eleitoID {
                                Text("Eleito")
                                    .font(.caption2.bold())
                                    .padding(.horizontal, 7)
                                    .padding(.vertical, 2)
                                    .background(verdeIPB, in: Capsule())
                                    .foregroundStyle(.white)
                            }
                        }
                        if !linha.unidade.isEmpty {
                            Text(linha.unidade)
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                    }
                    Spacer()
                    Text("\(linha.votos)")
                        .font(.headline.monospacedDigit())
                        .foregroundStyle(verdeIPB)
                }
                .padding(.vertical, 4)
            }

            if res.brancos > 0 || res.nulos > 0 {
                Text("Brancos: \(res.brancos) · Nulos: \(res.nulos)")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }
        }
        .padding(18)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
    }

    // MARK: - Painel de Detalhes Técnicos (recolhido em sheet)

    private var painelDetalhesTecnicos: some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    let st = controller.state.stats
                    VStack(alignment: .leading, spacing: 4) {
                        Text("Conexão BLE Mesh").font(.headline)
                        Text("Papel: \(controller.state.role) · Central: \(controller.centralStatusText) · Periférico: \(controller.peripheralStatusText)")
                            .font(.caption.monospaced())
                        Text("Pacotes RX: \(st.packetsRX) · TX: \(st.packetsTX) · Repassados (relay): \(st.packetsRelayed)")
                            .font(.caption.monospaced())
                        Text("Frames GATT RX: \(st.framesRX) · TX: \(st.framesTX) · Erros: \(st.errors)")
                            .font(.caption.monospaced())
                        if controller.state.role == "board" {
                            Text("Segredos RAM ativos: \(st.hasRoundSecrets ? "sim (aberto)" : "não (zerados — ADR-0013)")")
                                .font(.caption.monospaced())
                        }
                        if let tr = controller.state.voteTracker {
                            Text("Último recibo: \(tr.statusText) · latência: \(tr.latencyMS) ms · tentativas: \(tr.attempts)")
                                .font(.caption.monospaced())
                        }
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))

                    VStack(alignment: .leading, spacing: 6) {
                        Text("Aparelhos conectados (\(controller.state.peers.count))").font(.headline)
                        if controller.state.peers.isEmpty {
                            Text("Nenhum aparelho conectado.").font(.caption).foregroundStyle(.secondary)
                        } else {
                            ForEach(controller.state.peers) { p in
                                Text("\(p.peerID.prefix(14)) · MTU \(p.mtu) · RX \(p.framesRX) · TX \(p.framesTX)")
                                    .font(.caption2.monospaced())
                            }
                        }
                    }
                    .padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))

                    if controller.state.role == "idle" {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("Entrar com URI de pareamento").font(.headline)
                            TextField("votacao://ble/v1?p=...", text: $pairingURIInput)
                                .textFieldStyle(.roundedBorder)
                                .textInputAutocapitalization(.never)
                                .autocorrectionDisabled()
                            Button("Entrar usando URI") {
                                controller.startVoter(pairingURI: pairingURIInput)
                                mostrarDetalhesTecnicos = false
                            }
                            .buttonStyle(.borderedProminent)
                            .disabled(pairingURIInput.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        }
                        .padding(12)
                        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))
                    }

                    if controller.state.role == "board" {
                        VStack(alignment: .leading, spacing: 6) {
                            Toggle("Limitar Mesa a 1 conexão (testar multi-hop)", isOn: $controller.limitToOneDirectPeer)
                                .font(.subheadline.bold())
                            Text("Ao conectar o 1º celular (ponte), a Mesa pausa scan e advertising para forçar o 3º celular a passar pelo 2º.")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        .padding(12)
                        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))

                        VStack(alignment: .leading, spacing: 8) {
                            Text("Fallback QR de voto (V1:...)").font(.headline)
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
                            }
                        }
                        .padding(12)
                        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))
                    }

                    if let qr = controller.state.voteTracker?.qrVote, !qr.isEmpty {
                        VStack(alignment: .leading, spacing: 8) {
                            Text("QR de contingência do voto (V1:...)").font(.headline)
                            if let img = gerarQRCode(qr) {
                                Image(uiImage: img)
                                    .interpolation(.none)
                                    .resizable()
                                    .scaledToFit()
                                    .frame(width: 160, height: 160)
                            }
                            Button("Copiar string V1:") {
                                UIPasteboard.general.string = qr
                            }
                            .font(.caption)
                        }
                        .padding(12)
                        .background(Color(.secondarySystemBackground), in: RoundedRectangle(cornerRadius: 10))
                    }

                    HStack {
                        Button("Autoteste vetores v1") {
                            controller.runVectorCheck()
                        }
                        .buttonStyle(.bordered)
                        Spacer()
                        Button("Copiar logs") {
                            UIPasteboard.general.string = controller.allLogsText()
                        }
                        .buttonStyle(.bordered)
                    }

                    if let vc = controller.vectorCheck {
                        Text(vc.ok ? "Vetores v1: OK (\(vc.checks?.count ?? 0) checks)" : "Falha: \(vc.error ?? "")")
                            .font(.caption.bold())
                            .foregroundStyle(vc.ok ? verdeIPB : .red)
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
            .navigationTitle("Detalhes técnicos")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Fechar") { mostrarDetalhesTecnicos = false }
                }
            }
        }
    }

    private func mensagemHumanaRecibo(_ code: Int) -> String {
        switch code {
        case 1: "Esse token não foi reconhecido pela Mesa. Confira o código entregue no credenciamento."
        case 2: "Esse token já foi utilizado neste escrutínio."
        case 3: "Este escrutínio já foi encerrado pela Mesa."
        case 4: "Opção escolhida inválida para este escrutínio."
        default: "Não foi possível registrar seu voto. Tente novamente."
        }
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
