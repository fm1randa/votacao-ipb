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

    // Navegação inicial
    @State private var mostrarGerenciadorMesa = false
    @State private var mostrarNovaEleicao = false
    @State private var mostrarScannerPareamento = false
    @State private var mostrarEntrarRedeLocal = false
    @State private var enderecoRedeLocal = ""

    // Fluxo simples do Delegado / Sócio
    @State private var tokenDigitado = ""
    @State private var tokenSalvo = ""
    @State private var buscaNome = ""
    @State private var escolhaAtual: EscolhaVoto?
    @State private var confirmandoVoto = false
    @State private var confirmarSaida = false
    @State private var atribuicaoModal: AtribuicaoSnapshot?
    @State private var mostrarQRContingenciaVoto = false

    // Solicitação de acesso do Delegado (ADR-0017)
    @State private var etapaSemToken: EtapaSemToken = .digitarToken
    @State private var mostrarStatusSolicitacao = true
    @State private var buscaRolSolicitacao = ""
    @State private var foraNome = ""
    @State private var foraUnidade = ""
    @State private var foraNascimento = ""
    @State private var foraNato = false
    @State private var tokenParaMostrar: (nome: String, token: String)?
    @State private var confirmarDescartarSolicitacao = false
    @Environment(\.scenePhase) private var scenePhase

    // Solicitação de acesso na Mesa
    @State private var solicitacaoEditando: SolicitacaoFilaSnapshot?
    @State private var editNome = ""
    @State private var editLocal = ""
    @State private var editNascimento = ""
    @State private var editNato = false

    // Fluxo da Mesa (3 abas limpas)
    @State private var abaMesa = 0 // 0=Credenciamento/Chamada, 1=Votação, 2=Ata
    @State private var buscaRol = ""
    @State private var mostrarNovoVotante = false
    @State private var mostrarQRMesa = false
    @State private var mostrarScannerVotoMesa = false
    @State private var relatorioTexto = ""

    // Formulário Nova Eleição
    @State private var novaNome = ""
    @State private var novaSociedade = "UMP"
    @State private var novoAmbito = "federacao"
    @State private var novoAno = Calendar.current.component(.year, from: Date())

    // Formulário Novo Votante no Rol
    @State private var novoVotanteNome = ""
    @State private var novoVotanteLocal = ""
    @State private var novoVotanteNato = false
    @State private var novoVotanteNasc = ""

    // Painel técnico recolhido
    @State private var mostrarDetalhesTecnicos = false
    @State private var pairingURIInput = ""
    @State private var qrIngestInput = ""

    var body: some View {
        NavigationStack {
            ZStack {
                fundoPagina.ignoresSafeArea()
                if controller.state.role == "idle" {
                    if mostrarGerenciadorMesa {
                        telaGerenciadorEleicoes
                    } else {
                        telaInicial
                    }
                } else if controller.state.role == "board" {
                    telaMesa
                } else {
                    telaDelegado
                }
            }
            .navigationBarHidden(true)
        }
        .tint(verdeIPB)
        .onAppear {
            controller.refreshElections()
        }
        .sheet(isPresented: $mostrarDetalhesTecnicos) {
            painelDetalhesTecnicos
        }
        .sheet(isPresented: $mostrarNovaEleicao) {
            sheetNovaEleicao
        }
        .sheet(isPresented: $mostrarNovoVotante) {
            sheetNovoVotante
        }
        .sheet(isPresented: $mostrarQRMesa) {
            sheetQRMesa
        }
        .sheet(isPresented: $mostrarQRContingenciaVoto) {
            sheetQRContingenciaVoto
        }
        .sheet(item: Binding(
            get: { atribuicaoModal.map { IdentifiableAtribuicao(atrib: $0) } },
            set: { atribuicaoModal = $0?.atrib }
        )) { item in
            sheetAtribuicao(item.atrib)
        }
        .sheet(isPresented: $mostrarScannerPareamento) {
            QRScannerSheet(
                titulo: "Ler QR Code da eleição",
                instrucao: "Aponte a câmera para o QR Code na tela da Mesa (Bluetooth ou Wi-Fi)"
            ) { code in
                abrirQRCodeEleicao(code)
            }
        }
        .alert("Entrar pela rede local (Wi-Fi)", isPresented: $mostrarEntrarRedeLocal) {
            TextField("Ex.: 192.168.1.10:8090", text: $enderecoRedeLocal)
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled()
                .keyboardType(.URL)
            Button("Abrir") {
                abrirURLRedeLocal(enderecoRedeLocal)
            }
            Button("Cancelar", role: .cancel) {}
        } message: {
            Text("Digite o endereço exibido pela Mesa na mesma rede Wi-Fi.")
        }
        .sheet(isPresented: $mostrarScannerVotoMesa) {
            QRScannerSheet(
                titulo: "Ler QR de voto",
                instrucao: "Aponte a câmera para o QR Code exibido no celular do votante"
            ) { code in
                controller.boardIngestVoteQR(code)
            }
        }
        .alert(
            controller.lastIssuedToken?.nome ?? "Token entregue",
            isPresented: Binding(
                get: { controller.lastIssuedToken != nil },
                set: { if !$0 { controller.clearIssuedToken() } }
            )
        ) {
            Button("Copiar") {
                if let tok = controller.lastIssuedToken?.token {
                    UIPasteboard.general.string = tok
                }
                controller.clearIssuedToken()
            }
            Button("OK", role: .cancel) {
                controller.clearIssuedToken()
            }
        } message: {
            Text("Entregue este código de 4 caracteres ao votante:\n\n\(controller.lastIssuedToken?.token ?? "")")
        }
        .alert(
            "Seu Token",
            isPresented: Binding(
                get: { tokenParaMostrar != nil },
                set: { if !$0 { tokenParaMostrar = nil } }
            )
        ) {
            Button("Copiar") {
                if let tok = tokenParaMostrar?.token {
                    UIPasteboard.general.string = tok
                }
                tokenParaMostrar = nil
            }
            Button("Anotei", role: .cancel) { tokenParaMostrar = nil }
        } message: {
            Text("A Mesa aprovou a sua Solicitação e você já entrou na eleição.\n\n\(tokenParaMostrar?.token ?? "")\n\nAnote este código: ele não será mostrado de novo e você vai precisar dele se sair do app.")
        }
        .alert(
            "Já credenciado por Solicitação",
            isPresented: Binding(
                get: { controller.lastConflito != nil },
                set: { if !$0 { controller.clearConflito() } }
            )
        ) {
            Button("Reemitir Token") {
                controller.clearConflito()
                controller.boardReemitirToken()
            }
            Button("Cancelar", role: .cancel) { controller.clearConflito() }
        } message: {
            if let c = controller.lastConflito {
                let quando = c.credenciadoPorSolicitacaoEm.isEmpty ? "" : " às \(c.credenciadoPorSolicitacaoEm)"
                Text("\(c.nome)\(c.localNome.isEmpty ? "" : " (\(c.localNome))") já entrou por Solicitação de acesso\(quando). Se esta é a pessoa real, reemita o Token para ela: a Presença não sobe e a Reconciliação apura o voto do outro aparelho.")
            }
        }
        .sheet(item: $solicitacaoEditando) { sol in
            sheetEditarSolicitacao(sol)
        }
        .onChange(of: controller.tokenSolicitacaoRecebido?.token) { _, novo in
            guard novo != nil, let recebido = controller.tokenSolicitacaoRecebido else { return }
            controller.clearTokenSolicitacao()
            tokenDigitado = recebido.token
            tokenSalvo = recebido.token
            controller.voterValidateToken(recebido.token)
            tokenParaMostrar = recebido
        }
        .onChange(of: scenePhase) { _, fase in
            if fase == .active {
                controller.voterConsultarSolicitacao()
            }
        }
        .confirmationDialog(
            "Descartar o pedido?",
            isPresented: $confirmarDescartarSolicitacao,
            titleVisibility: .visible
        ) {
            Button("Descartar", role: .destructive) {
                controller.descartarSolicitacaoGuardada()
            }
            Button("Manter", role: .cancel) {}
        } message: {
            Text("Se a Mesa aprovar depois, o Token não chegará a este aparelho e você terá de procurar a Mesa.")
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
        etapaSemToken = .digitarToken
        mostrarStatusSolicitacao = true
        buscaRolSolicitacao = ""
        escolhaAtual = nil
        confirmandoVoto = false
        mostrarGerenciadorMesa = false
        controller.refreshElections()
    }

    private func abrirQRCodeEleicao(_ raw: String) {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        let lower = trimmed.lowercased()
        if lower.hasPrefix("http://") || lower.hasPrefix("https://") {
            abrirURLRedeLocal(trimmed)
        } else {
            controller.startVoter(pairingURI: trimmed)
        }
    }

    private func abrirURLRedeLocal(_ raw: String) {
        var text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        if !text.lowercased().hasPrefix("http://") && !text.lowercased().hasPrefix("https://") {
            text = "http://\(text)"
        }
        if let url = URL(string: text) {
            UIApplication.shared.open(url)
        }
    }

    // MARK: - Marca IPB

    private var marcaIPB: some View {
        Image("logo_ipb")
            .resizable()
            .scaledToFit()
            .frame(height: 52)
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
                    Text("Votação por escrutínio secreto,\nvia Bluetooth ou rede local.")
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
                        mostrarScannerPareamento = true
                    } label: {
                        Label("Ler QR Code da eleição", systemImage: "qrcode.viewfinder")
                            .font(.subheadline.weight(.semibold))
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 12)
                    }
                    .buttonStyle(.bordered)

                    Button {
                        mostrarEntrarRedeLocal = true
                    } label: {
                        Label("Entrar por endereço da rede local (Wi-Fi)", systemImage: "wifi")
                            .font(.footnote.weight(.medium))
                            .foregroundStyle(verdeIPB)
                    }
                    .padding(.top, 2)
                }
                .padding(18)
                .background(.white, in: RoundedRectangle(cornerRadius: 16))
                .shadow(color: .black.opacity(0.05), radius: 8, y: 2)

                if let guardada = controller.solicitacaoGuardada {
                    VStack(spacing: 10) {
                        Label("Solicitação aguardando a Mesa", systemImage: "hourglass")
                            .font(.headline)
                            .foregroundStyle(verdeIPB)
                        Text("O seu pedido de acesso (\(guardada.nome)) continua valendo. Entre de novo na eleição para continuar aguardando.")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                        Button {
                            mostrarStatusSolicitacao = true
                            controller.continuarSolicitacaoGuardada()
                        } label: {
                            Text("Continuar aguardando")
                                .font(.headline)
                                .frame(maxWidth: .infinity)
                                .padding(.vertical, 12)
                        }
                        .buttonStyle(.borderedProminent)
                        Button("Descartar pedido", role: .destructive) {
                            confirmarDescartarSolicitacao = true
                        }
                        .font(.footnote.weight(.medium))
                    }
                    .padding(18)
                    .background(.white, in: RoundedRectangle(cornerRadius: 16))
                    .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
                }

                VStack(alignment: .leading, spacing: 10) {
                    Text("Para a Mesa")
                        .font(.subheadline.bold())
                        .foregroundStyle(.secondary)
                    Button {
                        controller.refreshElections()
                        mostrarGerenciadorMesa = true
                    } label: {
                        Label("Gerenciar ou abrir eleição", systemImage: "person.3.sequence")
                            .font(.subheadline.weight(.semibold))
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 11)
                    }
                    .buttonStyle(.bordered)
                }
                .padding(16)
                .background(.white, in: RoundedRectangle(cornerRadius: 16))
                .shadow(color: .black.opacity(0.05), radius: 8, y: 2)

                if let err = controller.lastError {
                    Text(err)
                        .font(.footnote)
                        .foregroundStyle(.red)
                        .multilineTextAlignment(.center)
                }

                Button("Detalhes técnicos") {
                    mostrarDetalhesTecnicos = true
                }
                .font(.footnote)
                .foregroundStyle(.secondary)
                .padding(.top, 8)
            }
            .padding(20)
        }
    }

    // MARK: - Gerenciador de Eleições (Mesa)

    private var telaGerenciadorEleicoes: some View {
        ScrollView {
            VStack(spacing: 16) {
                HStack {
                    Button {
                        mostrarGerenciadorMesa = false
                    } label: {
                        Label("Voltar", systemImage: "chevron.left")
                            .font(.subheadline.weight(.semibold))
                    }
                    Spacer()
                }

                marcaIPB
                Text("Eleições")
                    .font(.title2.bold())
                    .foregroundStyle(verdeIPB)

                Button {
                    novaNome = ""
                    mostrarNovaEleicao = true
                } label: {
                    Label("Nova eleição", systemImage: "plus.circle.fill")
                        .font(.headline)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 13)
                }
                .buttonStyle(.borderedProminent)

                if controller.elections.isEmpty {
                    VStack(spacing: 8) {
                        Text("Nenhuma eleição criada ainda.")
                            .font(.subheadline.bold())
                        Text("Toque em \"Nova eleição\" para configurar uma Plenária ou Congresso real, ou crie uma eleição de exemplo abaixo para testar.")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                    }
                    .padding(20)
                    .frame(maxWidth: .infinity)
                    .background(.white, in: RoundedRectangle(cornerRadius: 16))
                } else {
                    VStack(spacing: 10) {
                        ForEach(controller.elections) { item in
                            VStack(alignment: .leading, spacing: 8) {
                                HStack(alignment: .top) {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(item.nome)
                                            .font(.headline)
                                            .foregroundStyle(verdeIPB)
                                        Text("\(item.sociedade) · \(rotuloAmbito(item.ambito)) · \(item.ano)")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                        Text("\(item.votantes) no rol · \(item.encerrada ? "Encerrada" : (item.aberta ? "Aberta" : "Em preparação"))")
                                            .font(.caption2)
                                            .foregroundStyle(.secondary)
                                    }
                                    Spacer()
                                }
                                HStack(spacing: 10) {
                                    Button("Abrir") {
                                        abaMesa = item.aberta ? 1 : 0
                                        controller.openElection(file: item.file)
                                    }
                                    .buttonStyle(.borderedProminent)

                                    Button("Excluir", role: .destructive) {
                                        controller.deleteElection(file: item.file)
                                    }
                                    .buttonStyle(.bordered)
                                }
                            }
                            .padding(16)
                            .background(.white, in: RoundedRectangle(cornerRadius: 14))
                            .shadow(color: .black.opacity(0.04), radius: 6, y: 2)
                        }
                    }
                }

                Divider().padding(.vertical, 4)

                Button("Simular eleição de exemplo (teste rápido)") {
                    abaMesa = 1
                    controller.startBoard()
                }
                .font(.footnote.weight(.medium))
                .foregroundStyle(.secondary)
            }
            .padding(20)
        }
    }

    // MARK: - Painel da Mesa (3 abas: Credenciamento, Votação, Ata)

    private var telaMesa: some View {
        let board = controller.state.board
        let termos = board?.termos

        return VStack(spacing: 0) {
            // Cabeçalho compacto da Mesa
            VStack(spacing: 8) {
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(board?.congress.nome ?? controller.state.anuncio?.entidadeNome ?? "Mesa")
                            .font(.headline)
                            .foregroundStyle(.white)
                            .lineLimit(1)
                        if let sas = controller.state.sas {
                            let lanAtiva = controller.state.lan?.running == true
                            Text("Código: \(sas) · \(lanAtiva ? "Bluetooth + Wi-Fi" : "Bluetooth")")
                                .font(.subheadline.monospaced().bold())
                                .foregroundStyle(.white.opacity(0.95))
                        }
                    }
                    Spacer()
                    Button {
                        mostrarQRMesa = true
                    } label: {
                        Image(systemName: "qrcode")
                            .font(.title3)
                            .foregroundStyle(.white)
                            .padding(8)
                            .background(.white.opacity(0.18), in: Circle())
                    }
                    Button("Sair") {
                        sairSessao()
                    }
                    .font(.subheadline.bold())
                    .foregroundStyle(.white)
                    .padding(.leading, 4)
                }

                Picker("Seção da Mesa", selection: $abaMesa) {
                    Text(termos?.credenciamento ?? "Credenciamento").tag(0)
                    Text("Votação").tag(1)
                    Text("Ata").tag(2)
                }
                .pickerStyle(.segmented)
                .colorScheme(.dark)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .background(verdeIPB)

            ScrollView {
                VStack(spacing: 14) {
                    if let err = controller.lastError {
                        Text(err)
                            .font(.footnote)
                            .foregroundStyle(.red)
                            .padding(10)
                            .frame(maxWidth: .infinity)
                            .background(.white, in: RoundedRectangle(cornerRadius: 10))
                    }

                    if abaMesa == 0 {
                        abaMesaCredenciamento(board)
                    } else if abaMesa == 1 {
                        abaMesaVotacao(board)
                    } else {
                        abaMesaAta(board)
                    }

                    Button("Detalhes técnicos") {
                        mostrarDetalhesTecnicos = true
                    }
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .padding(.top, 6)
                }
                .padding(16)
            }
        }
    }

    @ViewBuilder
    private func abaMesaCredenciamento(_ board: BoardManagementSnapshot?) -> some View {
        if let board {
            let q = board.quorum
            let termos = board.termos
            let lan = controller.state.lan

            // Cartão de Conexão (Bluetooth + Rede local Wi-Fi / Telão)
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("Conexão dos votantes")
                        .font(.headline)
                        .foregroundStyle(verdeIPB)
                    Spacer()
                    Button {
                        mostrarQRMesa = true
                    } label: {
                        Label("QR e Wi-Fi", systemImage: "qrcode")
                            .font(.caption.bold())
                    }
                    .buttonStyle(.bordered)
                }

                HStack(spacing: 8) {
                    Label("Bluetooth ativo", systemImage: "dot.radiowaves.left.and.right")
                        .font(.caption.bold())
                        .foregroundStyle(verdeIPB)
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .background(verdeSuave, in: Capsule())

                    Label(
                        lan?.running == true ? "Wi-Fi ativo" : "Wi-Fi desligado",
                        systemImage: "wifi"
                    )
                    .font(.caption.bold())
                    .foregroundStyle(lan?.running == true ? verdeIPB : .secondary)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 5)
                    .background(
                        lan?.running == true ? verdeSuave : Color.secondary.opacity(0.12),
                        in: Capsule()
                    )
                }

                if let lan, lan.running {
                    Text("Rede local: \(lan.url)  ·  Telão: /screen")
                        .font(.caption.monospaced())
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }
            .padding(16)
            .background(.white, in: RoundedRectangle(cornerRadius: 16))

            // Cartão de Quórum e Abertura
            VStack(alignment: .leading, spacing: 10) {
                HStack {
                    Text("Quórum")
                        .font(.headline)
                        .foregroundStyle(verdeIPB)
                    Spacer()
                    HStack(spacing: 6) {
                        Circle().fill(q.ok ? verdeIPB : Color.orange).frame(width: 9, height: 9)
                        Text(q.ok ? "Atingido" : "Aguardando")
                            .font(.caption.bold())
                            .foregroundStyle(q.ok ? verdeIPB : .orange)
                    }
                    .padding(.horizontal, 10)
                    .padding(.vertical, 4)
                    .background(q.ok ? verdeSuave : Color.orange.opacity(0.15), in: Capsule())
                }

                Text("Presentes: \(q.presentes) de \(q.rolTotal) no rol · Elegíveis: \(q.elegiveis) (mín. \(q.cargosAtivos) cargos)")
                    .font(.subheadline)
                if termos.usaUnidades {
                    Text("\(termos.unidade)s representadas: \(q.unidadesRepr) de \(q.unidadesTotal)")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }

                if !board.congress.aberturaDeclarada {
                    Button {
                        controller.boardDeclararAbertura()
                    } label: {
                        Text("Declarar abertura")
                            .font(.headline)
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 11)
                    }
                    .buttonStyle(.borderedProminent)
                    .disabled(!(q.ok && q.elegiveisOk))
                } else {
                    Text("Abertura declarada ✓ — pronto para abrir escrutínios na aba Votação.")
                        .font(.caption.bold())
                        .foregroundStyle(verdeIPB)
                }
            }
            .padding(16)
            .background(.white, in: RoundedRectangle(cornerRadius: 16))

            cartaoSolicitacoesMesa(board)

            // Botões de rol e reemissão
            HStack(spacing: 10) {
                Button {
                    novoVotanteNome = ""
                    novoVotanteLocal = ""
                    novoVotanteNato = false
                    novoVotanteNasc = ""
                    mostrarNovoVotante = true
                } label: {
                    Label("Cadastrar \(termos.votante)", systemImage: "person.badge.plus")
                        .font(.subheadline.weight(.semibold))
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)

                Button {
                    controller.boardReemitirToken()
                } label: {
                    Label("Reemitir token", systemImage: "key")
                        .font(.subheadline.weight(.semibold))
                }
                .buttonStyle(.bordered)
            }

            // Lista do rol
            VStack(alignment: .leading, spacing: 10) {
                TextField("Buscar no rol…", text: $buscaRol)
                    .padding(10)
                    .background(fundoPagina, in: RoundedRectangle(cornerRadius: 10))

                let lista = board.electors.filter { e in
                    let q = buscaRol.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                    return q.isEmpty || e.nome.lowercased().contains(q) || e.localNome.lowercased().contains(q)
                }

                if lista.isEmpty {
                    Text("Nenhuma pessoa cadastrada ainda. Toque em \"Cadastrar \(termos.votante)\" acima.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .padding(.vertical, 6)
                } else {
                    ForEach(lista) { e in
                        HStack(spacing: 10) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(e.nome)
                                    .font(.body.weight(.medium))
                                HStack(spacing: 6) {
                                    if !e.localNome.isEmpty {
                                        Text(e.localNome).font(.caption).foregroundStyle(.secondary)
                                    }
                                    if e.nato {
                                        Text("Nato").font(.caption2.bold()).foregroundStyle(verdeIPB)
                                    }
                                }
                                if let em = e.credenciadoPorSolicitacaoEm, !em.isEmpty {
                                    Label("Por Solicitação às \(em)", systemImage: "iphone.and.arrow.forward")
                                        .font(.caption2)
                                        .foregroundStyle(.secondary)
                                }
                            }
                            Spacer()
                            if !e.credenciado {
                                Button(termos.usaUnidades ? "Credenciar" : "Presente") {
                                    controller.boardCredenciar(id: e.id, nome: e.nome)
                                }
                                .buttonStyle(.borderedProminent)
                                .controlSize(.small)
                            } else {
                                Button(e.presente ? "Presente ✓" : "Ausente") {
                                    controller.boardSetPresente(id: e.id, presente: !e.presente)
                                }
                                .buttonStyle(.bordered)
                                .controlSize(.small)
                            }
                        }
                        .padding(.vertical, 4)
                        Divider()
                    }
                }
            }
            .padding(16)
            .background(.white, in: RoundedRectangle(cornerRadius: 16))
        }
    }

    @ViewBuilder
    private func abaMesaVotacao(_ board: BoardManagementSnapshot?) -> some View {
        // Cartão de escrutínio aberto
        if let an = controller.state.anuncio, an.electionStatus == 1 {
            VStack(alignment: .leading, spacing: 12) {
                HStack {
                    VStack(alignment: .leading, spacing: 2) {
                        Text("ESCRUTÍNIO \(an.escrutinioNum)")
                            .font(.caption.bold())
                            .foregroundStyle(.secondary)
                        Text(an.cargoNome)
                            .font(.title2.bold())
                            .foregroundStyle(verdeIPB)
                    }
                    Spacer()
                    Text("● Aberta")
                        .font(.caption.bold())
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .background(verdeSuave, in: Capsule())
                        .foregroundStyle(verdeIPB)
                }

                Text("\(an.votaramCount) de \(an.presentesCount) votaram")
                    .font(.title3.bold())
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

                Button {
                    mostrarScannerVotoMesa = true
                } label: {
                    Label("Ler QR de voto (contingência)", systemImage: "qrcode.viewfinder")
                        .font(.subheadline.weight(.semibold))
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 8)
                }
                .buttonStyle(.bordered)
            }
            .padding(16)
            .background(.white, in: RoundedRectangle(cornerRadius: 16))
        }

        if let res = controller.state.resultado {
            cartaoResultado(res)
        }

        // Lista de cargos da Diretoria
        if let board {
            VStack(alignment: .leading, spacing: 10) {
                Text("Cargos da Diretoria")
                    .font(.headline)
                    .foregroundStyle(verdeIPB)

                if !board.congress.aberturaDeclarada {
                    Text("Declare a abertura na aba \(board.termos.credenciamento) antes de abrir os escrutínios.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }

                ForEach(board.positions) { pos in
                    HStack(spacing: 10) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(pos.nome).font(.body.weight(.semibold))
                            if !pos.eleitoNome.isEmpty {
                                Text("Eleito: \(pos.eleitoNome)")
                                    .font(.caption.bold())
                                    .foregroundStyle(verdeIPB)
                            } else if pos.status == "em_eleicao" {
                                Text("Em votação agora")
                                    .font(.caption)
                                    .foregroundStyle(.orange)
                            } else if pos.ultimoEscrutinio > 0 {
                                Text("\(pos.ultimoEscrutinio)º escrutínio sem eleito")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            } else {
                                Text("Pendente")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        Spacer()
                        if pos.podeAbrir {
                            Button("Abrir 1º escr.") {
                                controller.boardOpenPosition(id: pos.id)
                            }
                            .buttonStyle(.borderedProminent)
                            .controlSize(.small)
                        } else if pos.podeProximoTurno {
                            Button("Abrir \(pos.ultimoEscrutinio + 1)º escr.") {
                                controller.boardOpenPosition(id: pos.id)
                            }
                            .buttonStyle(.borderedProminent)
                            .controlSize(.small)
                        }
                    }
                    .padding(.vertical, 4)
                    Divider()
                }
            }
            .padding(16)
            .background(.white, in: RoundedRectangle(cornerRadius: 16))

            if board.canUndo {
                Button {
                    controller.boardUndoLast()
                } label: {
                    Label("Desfazer: \(board.lastOpDesc)", systemImage: "arrow.uturn.backward")
                        .font(.footnote.weight(.medium))
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
            }
        }

        // Tokens de exemplo quando rodando em modo demo
        if let tokens = controller.state.spikeTokens, !tokens.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text("Tokens de teste (modo exemplo)")
                    .font(.subheadline.bold())
                    .foregroundStyle(verdeIPB)
                ForEach(tokens) { item in
                    HStack {
                        Text(item.token)
                            .font(.body.monospaced().bold())
                            .padding(.horizontal, 8)
                            .padding(.vertical, 3)
                            .background(verdeSuave, in: RoundedRectangle(cornerRadius: 6))
                            .foregroundStyle(verdeIPB)
                        Text(item.nome).font(.subheadline)
                        Spacer()
                        Button("Copiar") { UIPasteboard.general.string = item.token }
                            .font(.caption.bold())
                    }
                }
            }
            .padding(16)
            .background(.white, in: RoundedRectangle(cornerRadius: 16))
        }
    }

    @ViewBuilder
    private func abaMesaAta(_ board: BoardManagementSnapshot?) -> some View {
        if let board {
            VStack(alignment: .leading, spacing: 10) {
                Text("Diretoria Eleita")
                    .font(.headline)
                    .foregroundStyle(verdeIPB)
                ForEach(board.positions) { pos in
                    HStack {
                        Text(pos.nome).font(.subheadline.weight(.medium))
                        Spacer()
                        Text(pos.eleitoNome.isEmpty ? "—" : pos.eleitoNome)
                            .font(.subheadline.weight(pos.eleitoNome.isEmpty ? .regular : .bold))
                            .foregroundStyle(pos.eleitoNome.isEmpty ? .secondary : verdeIPB)
                    }
                    .padding(.vertical, 3)
                    Divider()
                }

                let resumo = board.resumoSolicitacoes
                if resumo.credenciados + resumo.recusadas + resumo.pendentes > 0 {
                    Text("Solicitações de acesso: \(resumo.credenciados) credenciado(s), \(resumo.recusadas) recusada(s), \(resumo.pendentes) pendente(s)")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }

                let texto = relatorioTexto.isEmpty ? controller.boardGenerateReport() : relatorioTexto
                ShareLink(item: texto) {
                    Label("Compartilhar Ata / Relatório", systemImage: "square.and.arrow.up")
                        .font(.headline)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 11)
                }
                .buttonStyle(.borderedProminent)
                .onAppear { relatorioTexto = controller.boardGenerateReport() }

                Button {
                    controller.boardSetEleicaoEncerrada(!board.congress.encerrada)
                } label: {
                    Text(board.congress.encerrada ? "Reabrir eleição" : "Encerrar eleição")
                        .font(.subheadline.weight(.semibold))
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 9)
                }
                .buttonStyle(.bordered)
            }
            .padding(16)
            .background(.white, in: RoundedRectangle(cornerRadius: 16))
        }
    }

    // MARK: - Solicitação de acesso na Mesa (ADR-0017)

    private func cartaoSolicitacoesMesa(_ board: BoardManagementSnapshot) -> some View {
        let termos = board.termos
        return VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("Solicitações de acesso")
                    .font(.headline)
                    .foregroundStyle(verdeIPB)
                Spacer()
                if !board.solicitacoes.isEmpty {
                    Text("\(board.solicitacoes.count)")
                        .font(.caption.bold())
                        .foregroundStyle(.white)
                        .padding(.horizontal, 8)
                        .padding(.vertical, 3)
                        .background(Color.orange, in: Capsule())
                }
            }

            Toggle(isOn: Binding(
                get: { board.solicitacoesAbertas },
                set: { controller.boardDefinirRecebimentoSolicitacoes(aberto: $0) }
            )) {
                VStack(alignment: .leading, spacing: 2) {
                    Text(board.solicitacoesAbertas ? "Recebendo Solicitações" : "Recebimento fechado")
                        .font(.subheadline.weight(.medium))
                    Text(board.solicitacoesAbertas
                         ? "Quem não tem Token pode pedir pelo celular."
                         : "Pedidos novos são recusados; os pendentes continuam aqui.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .tint(verdeIPB)

            ForEach(board.alertasSolicitacao) { alerta in
                HStack(alignment: .top, spacing: 8) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .foregroundStyle(.orange)
                    VStack(alignment: .leading, spacing: 2) {
                        Text("Tentativa duplicada às \(alerta.criadoEm)")
                            .font(.caption.bold())
                        Text("\(alerta.nome)\(alerta.localNome.isEmpty ? "" : " · \(alerta.localNome)") já tem Solicitação ou credenciamento. Confira com a pessoa.")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                    Spacer()
                    Button("Dispensar") {
                        controller.boardDispensarAlertaSolicitacao(id: alerta.id)
                    }
                    .font(.caption.bold())
                }
                .padding(10)
                .background(Color.orange.opacity(0.12), in: RoundedRectangle(cornerRadius: 10))
            }

            if board.solicitacoes.isEmpty {
                Text("Nenhuma Solicitação aguardando.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            } else {
                ForEach(board.solicitacoes) { sol in
                    VStack(alignment: .leading, spacing: 8) {
                        HStack(alignment: .top) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(sol.nome)
                                    .font(.body.weight(.semibold))
                                HStack(spacing: 6) {
                                    if !sol.localNome.isEmpty {
                                        Text(sol.localNome).font(.caption).foregroundStyle(.secondary)
                                    }
                                    if sol.nato {
                                        Text("Nato").font(.caption2.bold()).foregroundStyle(verdeIPB)
                                    }
                                    if !sol.nascimento.isEmpty {
                                        Text("Nasc. \(sol.nascimento)").font(.caption).foregroundStyle(.secondary)
                                    }
                                }
                            }
                            Spacer()
                            VStack(alignment: .trailing, spacing: 2) {
                                Text(sol.noRol ? "No rol" : "Fora do rol")
                                    .font(.caption2.bold())
                                    .foregroundStyle(sol.noRol ? verdeIPB : .orange)
                                    .padding(.horizontal, 8)
                                    .padding(.vertical, 3)
                                    .background(sol.noRol ? verdeSuave : Color.orange.opacity(0.15), in: Capsule())
                                Text(SolicitacaoAcesso.horario(sol.criadoEm))
                                    .font(.caption2)
                                    .foregroundStyle(.secondary)
                            }
                        }
                        HStack(spacing: 10) {
                            if sol.noRol {
                                Button("Aprovar") {
                                    controller.boardAprovarSolicitacao(id: sol.id)
                                }
                                .buttonStyle(.borderedProminent)
                            } else {
                                Button("Conferir e aprovar") {
                                    editNome = sol.nome
                                    editLocal = sol.localNome
                                    editNascimento = sol.nascimento
                                    editNato = sol.nato
                                    solicitacaoEditando = sol
                                }
                                .buttonStyle(.borderedProminent)
                            }
                            Button("Recusar", role: .destructive) {
                                controller.boardRecusarSolicitacao(id: sol.id)
                            }
                            .buttonStyle(.bordered)
                        }
                        .controlSize(.small)
                    }
                    .padding(.vertical, 4)
                    Divider()
                }
            }

            Text("Aprovar \(termos.usaUnidades ? "credencia" : "marca presença") e envia o Token direto ao celular de quem pediu.")
                .font(.caption2)
                .foregroundStyle(.secondary)
        }
        .padding(16)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
    }

    private func sheetEditarSolicitacao(_ sol: SolicitacaoFilaSnapshot) -> some View {
        let termos = controller.state.board?.termos
        return NavigationStack {
            Form {
                Section {
                    TextField("Nome completo", text: $editNome)
                    if termos?.usaUnidades == true {
                        TextField(termos?.unidade ?? "Unidade", text: $editLocal)
                            .disabled(editNato)
                        Toggle("Delegado nato", isOn: $editNato)
                    }
                    TextField("Nascimento (AAAA-MM-DD, opcional)", text: $editNascimento)
                        .textInputAutocapitalization(.never)
                } header: {
                    Text("Dados informados pelo celular")
                } footer: {
                    Text("Confira com a pessoa e corrija se preciso. Aprovar inclui no rol e credencia numa só Operação (desfazível).")
                }
            }
            .navigationTitle("Conferir Solicitação")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancelar") { solicitacaoEditando = nil }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Aprovar") {
                        controller.boardAprovarSolicitacaoEditada(
                            id: sol.id,
                            nome: editNome,
                            localNome: editNato ? "" : editLocal,
                            nascimento: editNascimento,
                            nato: editNato
                        )
                        solicitacaoEditando = nil
                    }
                    .disabled(editNome.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }

    // MARK: - Solicitação de acesso do Delegado (ADR-0017)

    private var recebimentoFechado: Bool {
        controller.state.anuncio?.solicitacoesAbertas == false
    }

    private var avisoRecebimentoFechado: some View {
        Text("A Mesa não está recebendo Solicitações agora. Procure a Mesa para ser credenciado.")
            .font(.footnote.weight(.medium))
            .foregroundStyle(.orange)
            .multilineTextAlignment(.center)
            .padding(10)
            .frame(maxWidth: .infinity)
            .background(Color.orange.opacity(0.12), in: RoundedRectangle(cornerRadius: 10))
    }

    private func botaoVoltarParaToken() -> some View {
        Button {
            etapaSemToken = .digitarToken
        } label: {
            Label("Já tenho Token", systemImage: "chevron.left")
                .font(.subheadline.weight(.medium))
        }
    }

    private var cartaoRolSolicitacao: some View {
        let rol = controller.state.rol ?? []
        let lista = SolicitacaoAcesso.filtrarRol(rol, busca: buscaRolSolicitacao)
        return VStack(alignment: .leading, spacing: 12) {
            botaoVoltarParaToken()
            Text("Encontre o seu nome")
                .font(.headline)
            Text("Toque no seu nome para pedir acesso à Mesa. Você pode buscar pelo nome ou pela UMP Local.")
                .font(.subheadline)
                .foregroundStyle(.secondary)

            if recebimentoFechado {
                avisoRecebimentoFechado
            }

            TextField("Buscar nome ou UMP Local…", text: $buscaRolSolicitacao)
                .padding(10)
                .background(fundoPagina, in: RoundedRectangle(cornerRadius: 10))
                .autocorrectionDisabled()

            if rol.isEmpty {
                HStack(spacing: 8) {
                    ProgressView()
                    Text("Recebendo o rol da Mesa…")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                }
                .padding(.vertical, 6)
            } else if lista.isEmpty {
                Text("Nenhum nome encontrado.")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
                    .padding(.vertical, 6)
            } else {
                ForEach(lista.prefix(60)) { v in
                    Button {
                        mostrarStatusSolicitacao = true
                        controller.voterSolicitarAcesso(electorID: v.electorID)
                    } label: {
                        HStack {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(v.nome)
                                    .font(.body.weight(.medium))
                                    .foregroundStyle(.primary)
                                if !v.unidade.isEmpty {
                                    Text(v.unidade).font(.caption).foregroundStyle(.secondary)
                                }
                            }
                            Spacer()
                            Image(systemName: "chevron.right")
                                .font(.caption)
                                .foregroundStyle(.secondary)
                        }
                        .padding(.vertical, 6)
                    }
                    .disabled(recebimentoFechado)
                    Divider()
                }
            }

            Button {
                foraNome = buscaRolSolicitacao
                etapaSemToken = .foraDoRol
            } label: {
                Text("Não estou na lista")
                    .font(.subheadline.weight(.semibold))
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 8)
            }
            .buttonStyle(.bordered)
            .disabled(recebimentoFechado)
        }
        .padding(22)
        .frame(maxWidth: .infinity)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
    }

    private var cartaoForaDoRol: some View {
        let pedeUnidade = controller.state.anuncio?.foraDoRolPedeUnidade == true
        let erro = SolicitacaoAcesso.erroForaDoRol(
            nome: foraNome, unidade: foraUnidade, nato: foraNato, pedeUnidade: pedeUnidade
        )
        return VStack(alignment: .leading, spacing: 12) {
            Button {
                etapaSemToken = .rol
            } label: {
                Label("Voltar à lista", systemImage: "chevron.left")
                    .font(.subheadline.weight(.medium))
            }
            Text("Não estou na lista")
                .font(.headline)
            Text("Informe os seus dados. A Mesa confere e, se aprovar, o seu Token chega aqui.")
                .font(.subheadline)
                .foregroundStyle(.secondary)

            if recebimentoFechado {
                avisoRecebimentoFechado
            }

            TextField("Nome completo", text: $foraNome)
                .padding(10)
                .background(fundoPagina, in: RoundedRectangle(cornerRadius: 10))
            if pedeUnidade {
                TextField("UMP Local", text: $foraUnidade)
                    .padding(10)
                    .background(fundoPagina, in: RoundedRectangle(cornerRadius: 10))
                    .disabled(foraNato)
                    .opacity(foraNato ? 0.5 : 1)
            }
            TextField("Nascimento (AAAA-MM-DD, opcional)", text: $foraNascimento)
                .padding(10)
                .background(fundoPagina, in: RoundedRectangle(cornerRadius: 10))
                .textInputAutocapitalization(.never)
                .keyboardType(.numbersAndPunctuation)
            if pedeUnidade {
                Toggle("Sou Delegado nato", isOn: $foraNato)
                    .tint(verdeIPB)
                Text("Nato: membro por ofício (Diretoria atual e Secretários de Atividades). A Mesa confere.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
            }

            Button {
                mostrarStatusSolicitacao = true
                controller.voterSolicitarAcessoForaDoRol(
                    nome: foraNome,
                    localNome: (pedeUnidade && !foraNato) ? foraUnidade : "",
                    nascimento: foraNascimento,
                    nato: pedeUnidade && foraNato
                )
            } label: {
                Text("Pedir acesso à Mesa")
                    .font(.headline)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 12)
            }
            .buttonStyle(.borderedProminent)
            .disabled(erro != nil || recebimentoFechado)

            if let erro, !foraNome.isEmpty {
                Text(erro)
                    .font(.caption)
                    .foregroundStyle(.orange)
            }
        }
        .padding(22)
        .frame(maxWidth: .infinity)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
    }

    private func cartaoStatusSolicitacao(_ sol: SolicitacaoSnapshot) -> some View {
        let aviso = SolicitacaoAcesso.aviso(status: sol.status)
        return VStack(spacing: 14) {
            if aviso.aguardando {
                ProgressView()
                    .scaleEffect(1.2)
                    .padding(.top, 6)
            } else {
                Image(systemName: aviso.podePedirDeNovo ? "xmark.circle" : "exclamationmark.circle")
                    .font(.system(size: 40))
                    .foregroundStyle(.orange)
            }
            Text(aviso.titulo)
                .font(.headline)
                .multilineTextAlignment(.center)
            Text(sol.nome)
                .font(.title3.bold())
                .foregroundStyle(verdeIPB)
                .multilineTextAlignment(.center)
            Text(aviso.texto)
                .font(.subheadline)
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)

            if aviso.podePedirDeNovo {
                Button {
                    mostrarStatusSolicitacao = false
                    etapaSemToken = sol.foraDoRol ? .foraDoRol : .rol
                } label: {
                    Text("Pedir de novo")
                        .font(.headline)
                        .frame(maxWidth: .infinity)
                        .padding(.vertical, 12)
                }
                .buttonStyle(.borderedProminent)
            }
            if !aviso.aguardando {
                Button("Já tenho Token") {
                    mostrarStatusSolicitacao = false
                    etapaSemToken = .digitarToken
                }
                .font(.subheadline.weight(.medium))
            }
        }
        .padding(22)
        .frame(maxWidth: .infinity)
        .background(.white, in: RoundedRectangle(cornerRadius: 16))
        .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
    }

    // MARK: - Fluxo do Delegado / Sócio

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
                        Text("Área de Votação")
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
                    if let sol = controller.state.solicitacao, mostrarStatusSolicitacao {
                        cartaoStatusSolicitacao(sol)
                    } else {
                        switch etapaSemToken {
                        case .digitarToken: cartaoDigitarToken
                        case .rol: cartaoRolSolicitacao
                        case .foraDoRol: cartaoForaDoRol
                        }
                    }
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

            if let tv = controller.state.tokenValidation {
                Text(tv.message)
                    .font(.footnote.weight(.medium))
                    .foregroundStyle(tv.pending ? .secondary : (tv.valid ? verdeIPB : .orange))
                    .multilineTextAlignment(.center)
            }

            Button {
                let tok = tokenDigitado.trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
                tokenSalvo = tok
                controller.voterValidateToken(tok)
            } label: {
                Text("Continuar")
                    .font(.headline)
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 12)
            }
            .buttonStyle(.borderedProminent)
            .disabled(tokenDigitado.count != 4)

            Button {
                buscaRolSolicitacao = ""
                etapaSemToken = .rol
            } label: {
                Text("Não tenho Token")
                    .font(.subheadline.weight(.semibold))
                    .frame(maxWidth: .infinity)
                    .padding(.vertical, 8)
            }
            .buttonStyle(.bordered)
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

        if let tv = controller.state.tokenValidation, tv.resolved, !tv.valid {
            VStack(spacing: 8) {
                Text(tv.message)
                    .font(.footnote.weight(.semibold))
                    .foregroundStyle(.orange)
                    .multilineTextAlignment(.center)
                Button("Trocar token") {
                    tokenSalvo = ""
                    tokenDigitado = ""
                }
                .font(.footnote.bold())
            }
            .padding(12)
            .frame(maxWidth: .infinity)
            .background(Color.orange.opacity(0.12), in: RoundedRectangle(cornerRadius: 12))
        }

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
                    Text(an?.electionStatus == 3 ? "Eleição encerrada." : "Nenhuma votação aberta no momento.")
                        .font(.subheadline)
                        .foregroundStyle(.secondary)
                    Spacer()
                    Circle().fill(Color.gray.opacity(0.4)).frame(width: 10, height: 10)
                }
                if an?.electionStatus != 3 {
                    Text("Aguarde a Mesa abrir o próximo escrutínio.")
                        .font(.footnote)
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .padding(18)
            .background(.white, in: RoundedRectangle(cornerRadius: 16))
            .shadow(color: .black.opacity(0.05), radius: 8, y: 2)
        }

        if let historico = controller.state.resultadosHistorico, !historico.isEmpty {
            ForEach(historico.reversed()) { res in
                cartaoResultado(res)
            }
        } else if let res = controller.state.resultado {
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

            if !ced.atribuicaoRef.isEmpty {
                Button("O que faz este cargo? Ler atribuições") {
                    atribuicaoModal = controller.atribuicaoPorRef(ced.atribuicaoRef)
                }
                .font(.footnote.weight(.semibold))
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
                if !tr.qrVote.isEmpty {
                    Button("Sem sinal? Mostrar QR do voto") {
                        mostrarQRContingenciaVoto = true
                    }
                    .font(.footnote.weight(.semibold))
                }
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

    // MARK: - Cartão de Resultado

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

    // MARK: - Sheets auxiliares

    private var sheetNovaEleicao: some View {
        NavigationStack {
            Form {
                Section("Identificação") {
                    TextField("Nome da entidade (ex.: Federação de UMPs)", text: $novaNome)
                    Picker("Sociedade Interna", selection: $novaSociedade) {
                        ForEach(["UMP", "UPA", "UPH", "SAF", "UCP"], id: \.self) { s in
                            Text(s).tag(s)
                        }
                    }
                    Picker("Âmbito", selection: $novoAmbito) {
                        Text("Local (Plenária)").tag("local")
                        Text("Federação").tag("federacao")
                        Text("Confederação Sinodal").tag("sinodal")
                        if novaSociedade != "UCP" {
                            Text("Confederação Nacional").tag("nacional")
                        }
                    }
                    Stepper("Ano: \(String(novoAno))", value: $novoAno, in: 2024...2035)
                }
                Section {
                    Text("Os cargos da Diretoria e as regras de quórum são configurados automaticamente conforme o GTSI.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
            .navigationTitle("Nova eleição")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancelar") { mostrarNovaEleicao = false }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Criar") {
                        abaMesa = 0
                        controller.createElection(
                            ambito: novoAmbito,
                            sociedade: novaSociedade,
                            nome: novaNome,
                            ano: novoAno
                        )
                        mostrarNovaEleicao = false
                    }
                    .disabled(novaNome.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }

    private var sheetNovoVotante: some View {
        let termos = controller.state.board?.termos
        return NavigationStack {
            Form {
                Section(termos?.votante ?? "Votante") {
                    TextField("Nome completo", text: $novoVotanteNome)
                    if termos?.usaUnidades == true {
                        TextField(termos?.unidade ?? "Unidade", text: $novoVotanteLocal)
                            .disabled(novoVotanteNato)
                        Toggle("Delegado nato", isOn: $novoVotanteNato)
                    }
                    TextField("Nascimento (AAAA-MM-DD, opcional)", text: $novoVotanteNasc)
                        .textInputAutocapitalization(.never)
                }
            }
            .navigationTitle("Cadastrar \(termos?.votante ?? "Votante")")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancelar") { mostrarNovoVotante = false }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Salvar") {
                        controller.boardAddElector(
                            nome: novoVotanteNome,
                            localNome: novoVotanteLocal,
                            nato: novoVotanteNato,
                            nascimento: novoVotanteNasc
                        )
                        mostrarNovoVotante = false
                    }
                    .disabled(novoVotanteNome.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            }
        }
    }

    private var sheetQRMesa: some View {
        let lan = controller.state.lan
        let lanAtiva = lan?.running == true

        return NavigationStack {
            ScrollView {
                VStack(spacing: 20) {
                    // 1) Bluetooth (sempre ativo)
                    VStack(spacing: 14) {
                        HStack {
                            Label("Bluetooth (sem internet)", systemImage: "dot.radiowaves.left.and.right")
                                .font(.headline)
                                .foregroundStyle(verdeIPB)
                            Spacer()
                            Text("Ativo")
                                .font(.caption.bold())
                                .foregroundStyle(verdeIPB)
                                .padding(.horizontal, 8)
                                .padding(.vertical, 3)
                                .background(verdeSuave, in: Capsule())
                        }

                        if let uri = controller.state.pairingURI, let img = gerarQRCode(uri) {
                            Image(uiImage: img)
                                .interpolation(.none)
                                .resizable()
                                .scaledToFit()
                                .frame(width: 210, height: 210)
                        }
                        if let sas = controller.state.sas {
                            Text("Código: \(sas)")
                                .font(.title.monospaced().bold())
                                .foregroundStyle(verdeIPB)
                        }
                        Text("Para quem usa o aplicativo Votação IPB. Os votantes podem ler este QR Code ou tocar em \"Entrar para votar\" e conferir o código acima.")
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                    }
                    .padding(16)
                    .frame(maxWidth: .infinity)
                    .background(.white, in: RoundedRectangle(cornerRadius: 16))

                    // 2) Rede local (Wi-Fi / Navegador / Telão)
                    VStack(alignment: .leading, spacing: 14) {
                        Toggle(isOn: Binding(
                            get: { lanAtiva },
                            set: { on in
                                if on { controller.startLAN() } else { controller.stopLAN() }
                            }
                        )) {
                            VStack(alignment: .leading, spacing: 2) {
                                Label("Rede local (Wi-Fi / Telão)", systemImage: "wifi")
                                    .font(.headline)
                                    .foregroundStyle(verdeIPB)
                                Text("Navegador para quem não tem o app + projeção do Telão")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                        }

                        if let lan, lan.running {
                            Divider()

                            VStack(spacing: 10) {
                                if let img = gerarQRCode(lan.url) {
                                    Image(uiImage: img)
                                        .interpolation(.none)
                                        .resizable()
                                        .scaledToFit()
                                        .frame(width: 190, height: 190)
                                }
                                Text("QR Code para abrir no navegador (Wi-Fi)")
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                            }
                            .frame(maxWidth: .infinity)

                            VStack(alignment: .leading, spacing: 8) {
                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text("Votação pelo navegador")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                        Text(lan.url)
                                            .font(.subheadline.monospaced().bold())
                                    }
                                    Spacer()
                                    Button("Copiar") {
                                        UIPasteboard.general.string = lan.url
                                    }
                                    .buttonStyle(.bordered)
                                }

                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text("Telão de projeção")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                        Text(lan.screenURL)
                                            .font(.subheadline.monospaced().bold())
                                    }
                                    Spacer()
                                    Button("Copiar") {
                                        UIPasteboard.general.string = lan.screenURL
                                    }
                                    .buttonStyle(.bordered)
                                    Button("Abrir") {
                                        abrirURLRedeLocal(lan.screenURL)
                                    }
                                    .buttonStyle(.borderedProminent)
                                }

                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text("PIN da Mesa no navegador (/board)")
                                            .font(.caption)
                                            .foregroundStyle(.secondary)
                                        Text(lan.pin)
                                            .font(.title3.monospaced().bold())
                                            .foregroundStyle(verdeIPB)
                                    }
                                    Spacer()
                                    Button("Copiar") {
                                        UIPasteboard.general.string = lan.pin
                                    }
                                    .buttonStyle(.bordered)
                                }
                            }
                        } else {
                            Text("Ligue esta opção quando houver Wi-Fi ou ponto de acesso no local e quiser liberar votação pelo navegador ou projetar o Telão.")
                                .font(.footnote)
                                .foregroundStyle(.secondary)
                        }
                    }
                    .padding(16)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(.white, in: RoundedRectangle(cornerRadius: 16))
                }
                .padding(16)
            }
            .background(fundoPagina)
            .navigationTitle("Acesso à Eleição")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Fechar") { mostrarQRMesa = false }
                }
            }
        }
    }

    private var sheetQRContingenciaVoto: some View {
        NavigationStack {
            VStack(spacing: 16) {
                Text("QR Code do seu voto")
                    .font(.title3.bold())
                    .foregroundStyle(verdeIPB)
                if let qr = controller.state.voteTracker?.qrVote, let img = gerarQRCode(qr) {
                    Image(uiImage: img)
                        .interpolation(.none)
                        .resizable()
                        .scaledToFit()
                        .frame(width: 240, height: 240)
                }
                Text("Mostre este código para a câmera da Mesa. Seu voto continua criptografado em sigilo.")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                    .padding(.horizontal)
            }
            .padding()
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Fechar") { mostrarQRContingenciaVoto = false }
                }
            }
        }
    }

    private func sheetAtribuicao(_ atrib: AtribuicaoSnapshot) -> some View {
        NavigationStack {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    Text(atrib.ref)
                        .font(.caption.bold())
                        .foregroundStyle(.secondary)
                    ForEach(atrib.itens, id: \.self) { item in
                        Text(item).font(.body)
                    }
                    if let nota = atrib.nota, !nota.isEmpty {
                        Text(nota)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .padding(.top, 6)
                    }
                }
                .padding()
            }
            .navigationTitle("Atribuições do cargo")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Fechar") { atribuicaoModal = nil }
                }
            }
        }
    }

    // MARK: - Painel de Detalhes Técnicos (recolhido)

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
                            Text("Colar QR de voto (V1:...)").font(.headline)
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

    private func rotuloAmbito(_ a: String) -> String {
        switch a {
        case "local": "Local (Plenária)"
        case "federacao": "Federação"
        case "sinodal": "Confederação Sinodal"
        case "nacional": "Confederação Nacional"
        default: a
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

private enum EtapaSemToken {
    case digitarToken
    case rol
    case foraDoRol
}

private struct IdentifiableAtribuicao: Identifiable {
    let atrib: AtribuicaoSnapshot
    var id: String { atrib.ref }
}
