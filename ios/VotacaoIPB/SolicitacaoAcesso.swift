import Foundation

/// Regras da tela de Solicitação de acesso do Delegado (ADR-0017), sem SwiftUI.
enum SolicitacaoAcesso {
    /// Filtra o rol difundido pela Mesa pelo nome ou pela UMP Local,
    /// ignorando acentos e caixa.
    static func filtrarRol(_ rol: [VotavelSnapshot], busca: String) -> [VotavelSnapshot] {
        let q = normalizar(busca)
        guard !q.isEmpty else { return rol }
        return rol.filter { normalizar($0.nome).contains(q) || normalizar($0.unidade).contains(q) }
    }

    /// Confere o formulário "não estou na lista" antes de enviar. Nos Âmbitos
    /// federados (`pedeUnidade`) a UMP Local é obrigatória, salvo Nato; no local
    /// basta o nome. A Mesa confere de novo (pedido fora da regra volta inválida).
    static func erroForaDoRol(nome: String, unidade: String, nato: Bool, pedeUnidade: Bool) -> String? {
        if nome.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return "Informe o seu nome."
        }
        if pedeUnidade && !nato && unidade.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return "Informe a sua UMP Local ou marque Nato."
        }
        return nil
    }

    struct Aviso: Equatable {
        let titulo: String
        let texto: String
        /// Ainda esperando a decisão da Mesa (mostra "Aguardando a Mesa").
        let aguardando: Bool
        /// Pode fazer uma Solicitação nova (ex.: depois de uma recusa).
        let podePedirDeNovo: Bool
    }

    /// Aviso mostrado ao Delegado para cada status da Solicitação.
    static func aviso(status: String) -> Aviso {
        switch status {
        case "enviando", "pendente":
            return Aviso(
                titulo: "Aguardando a Mesa",
                texto: "Sua Solicitação foi \(status == "enviando" ? "enviada" : "recebida"). Assim que a Mesa aprovar, o seu Token aparece aqui e você entra automaticamente. Mantenha o app aberto e o Bluetooth ligado.",
                aguardando: true, podePedirDeNovo: false
            )
        case "aprovada":
            return Aviso(
                titulo: "Solicitação aprovada",
                texto: "A Mesa aprovou a sua Solicitação. Recebendo o seu Token…",
                aguardando: true, podePedirDeNovo: false
            )
        case "recusada":
            return Aviso(
                titulo: "Solicitação recusada",
                texto: "A Mesa recusou a sua Solicitação. Confira os dados e peça de novo, ou procure a Mesa.",
                aguardando: false, podePedirDeNovo: true
            )
        case "duplicada":
            return Aviso(
                titulo: "Este nome já pediu acesso",
                texto: "Já existe uma Solicitação ou um credenciamento para este nome. Procure a Mesa.",
                aguardando: false, podePedirDeNovo: false
            )
        case "fechada":
            return Aviso(
                titulo: "A Mesa não está recebendo Solicitações",
                texto: "O recebimento de Solicitações está fechado. Procure a Mesa para ser credenciado.",
                aguardando: false, podePedirDeNovo: false
            )
        case "encerrada":
            return Aviso(
                titulo: "Eleição encerrada",
                texto: "A Eleição foi encerrada e não recebe mais Solicitações.",
                aguardando: false, podePedirDeNovo: false
            )
        default:
            return Aviso(
                titulo: "Solicitação inválida",
                texto: "A Mesa não aceitou os dados enviados. Confira o nome e a UMP Local (ou Nato) e peça de novo.",
                aguardando: false, podePedirDeNovo: true
            )
        }
    }

    enum AcaoGuardada: Equatable {
        case nada
        case guardar(SolicitacaoGuardada)
        case restaurar(String)
        case limpar
    }

    /// Mantém a Solicitação viva entre aberturas do app: o motor entrega o pedido
    /// em andamento num texto opaco (`solicitacao.salva`) que o app guarda e
    /// devolve com `voter_restaurar_solicitacao` depois de parear de novo.
    static func sincronizarGuardada(
        solicitacao: SolicitacaoSnapshot?,
        pairingURI: String?,
        guardada: SolicitacaoGuardada?,
        jaTentouRestaurar: Bool
    ) -> AcaoGuardada {
        guard let sol = solicitacao else {
            if let guardada, !jaTentouRestaurar { return .restaurar(guardada.salva) }
            return .nada
        }
        if let salva = sol.salva, !salva.isEmpty, let uri = pairingURI, !uri.isEmpty {
            let nova = SolicitacaoGuardada(salva: salva, pairingURI: uri, nome: sol.nome)
            return nova == guardada ? .nada : .guardar(nova)
        }
        if sol.status != "enviando" && sol.status != "pendente" {
            return guardada == nil ? .nada : .limpar
        }
        return .nada
    }

    /// "AAAA-MM-DD HH:MM:SS" (ou já "HH:MM") → "HH:MM".
    static func horario(_ criadoEm: String) -> String {
        let hora = criadoEm.split(separator: " ").last.map(String.init) ?? criadoEm
        return String(hora.prefix(5))
    }

    private static func normalizar(_ s: String) -> String {
        s.trimmingCharacters(in: .whitespacesAndNewlines)
            .folding(options: [.diacriticInsensitive, .caseInsensitive], locale: Locale(identifier: "pt_BR"))
    }
}

/// Pedido em andamento guardado no aparelho (UserDefaults) para sobreviver a
/// fechar e reabrir o app.
struct SolicitacaoGuardada: Codable, Equatable, Sendable {
    let salva: String
    let pairingURI: String
    let nome: String

    private static let chave = "solicitacao_acesso_guardada"

    static func carregar(_ defaults: UserDefaults = .standard) -> SolicitacaoGuardada? {
        guard let data = defaults.data(forKey: chave) else { return nil }
        return try? JSONDecoder().decode(SolicitacaoGuardada.self, from: data)
    }

    func gravar(_ defaults: UserDefaults = .standard) {
        if let data = try? JSONEncoder().encode(self) {
            defaults.set(data, forKey: Self.chave)
        }
    }

    static func apagar(_ defaults: UserDefaults = .standard) {
        defaults.removeObject(forKey: chave)
    }
}
