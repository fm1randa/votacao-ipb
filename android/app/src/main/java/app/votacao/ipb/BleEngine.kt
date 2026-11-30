package app.votacao.ipb

import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.util.TimeZone

data class OutboundPeer(val peerId: String, val frames: List<ByteArray>)

data class ElectionListItem(
    val file: String,
    val nome: String,
    val ambito: String,
    val sociedade: String,
    val ano: Int,
    val aberta: Boolean,
    val encerrada: Boolean,
    val votantes: Int,
    val operacoes: Int,
    val ativa: Boolean,
    val configurada: Boolean,
)

data class TerminologiaSnapshot(
    val evento: String,
    val votante: String,
    val votantes: String,
    val credenciamento: String,
    val unidade: String,
    val usaUnidades: Boolean,
)

data class CongressSnapshot(
    val id: Long,
    val arquivo: String,
    val ambito: String,
    val sociedade: String,
    val nome: String,
    val ano: Int,
    val aberturaDeclarada: Boolean,
    val encerrada: Boolean,
)

data class QuorumSnapshot(
    val ambito: String,
    val ok: Boolean,
    val presentes: Int,
    val credenciados: Int,
    val rolTotal: Int,
    val unidadesTotal: Int,
    val unidadesRepr: Int,
    val elegiveis: Int,
    val cargosAtivos: Int,
    val elegiveisOk: Boolean,
    val tokensEntregues: Int,
    val reemissoes: Int,
)

data class LocalSnapshot(val id: Long, val nome: String)

data class ElectorSnapshot(
    val id: Long,
    val nome: String,
    val localNome: String,
    val nato: Boolean,
    val nascimento: String,
    val credenciado: Boolean,
    val presente: Boolean,
    val credenciadoPorSolicitacaoEm: String = "",
)

/** Linha da fila de Solicitações de acesso na Mesa (ADR-0017). */
data class SolicitacaoFilaSnapshot(
    val id: Long,
    val electorId: Long,
    val nome: String,
    val localNome: String,
    val nascimento: String,
    val nato: Boolean,
    val noRol: Boolean,
    val criadoEm: String,
)

/** Tentativa duplicada de Solicitação para o mesmo nome do rol. */
data class AlertaSolicitacaoSnapshot(
    val id: Long,
    val electorId: Long,
    val nome: String,
    val localNome: String,
    val criadoEm: String,
)

data class ResumoSolicitacoesSnapshot(val credenciados: Int = 0, val recusadas: Int = 0, val pendentes: Int = 0)

/** A Mesa tentou credenciar quem já entrou por Solicitação: oferecer Reemitir Token. */
data class ConflitoSolicitacaoSnapshot(
    val electorId: Long,
    val nome: String,
    val localNome: String,
    val credenciadoPorSolicitacaoEm: String,
    val mensagem: String,
)

/** Solicitação de acesso feita por este aparelho (Delegado sem Token). */
data class SolicitacaoSnapshot(
    val electorId: Long,
    val nome: String,
    val foraDoRol: Boolean,
    /** enviando | pendente | aprovada | recusada | duplicada | fechada | encerrada | invalida */
    val status: String,
    val token: String,
    val attempts: Int,
    /** Pedido em andamento para guardar no aparelho e restaurar ao reabrir o app. */
    val salva: String,
)

data class PositionSnapshot(
    val id: Long,
    val nome: String,
    val role: String,
    val seq: Int,
    val status: String,
    val eleitoNome: String,
    val ultimoEscrutinio: Int,
    val podeAbrir: Boolean,
    val podeProximoTurno: Boolean,
    val atribuicaoRef: String,
)

data class BoardManagementSnapshot(
    val congress: CongressSnapshot,
    val termos: TerminologiaSnapshot,
    val quorum: QuorumSnapshot,
    val locals: List<LocalSnapshot>,
    val electors: List<ElectorSnapshot>,
    val positions: List<PositionSnapshot>,
    val hasOpenRound: Boolean,
    val canUndo: Boolean,
    val lastOpDesc: String,
    val solicitacoes: List<SolicitacaoFilaSnapshot> = emptyList(),
    val solicitacoesAbertas: Boolean = true,
    val alertasSolicitacao: List<AlertaSolicitacaoSnapshot> = emptyList(),
    val resumoSolicitacoes: ResumoSolicitacoesSnapshot = ResumoSolicitacoesSnapshot(),
)

data class AtribuicaoSnapshot(val ref: String, val itens: List<String>, val nota: String)

data class TokenValidationSnapshot(
    val token: String,
    val pending: Boolean,
    val resolved: Boolean,
    val valid: Boolean,
    val message: String,
)

data class SpikeTokenInfo(val electorId: Long, val nome: String, val token: String)

data class PeerSnapshot(val peerId: String, val mtu: Int, val framesRx: Long, val framesTx: Long)

data class PendingPairing(
    val electionId: String,
    val sas: String,
    val entidadeNome: String,
    val pairingUri: String,
)

data class AnuncioSnapshot(
    val stateVer: Long,
    val electionStatus: Int,
    val statusLabel: String,
    val aberturaDeclarada: Boolean,
    val solicitacoesAbertas: Boolean,
    val foraDoRolPedeUnidade: Boolean,
    val roundId: Long,
    val escrutinioNum: Int,
    val votaramCount: Int,
    val presentesCount: Int,
    val receiptsVer: Long,
    val resultVer: Long,
    val entidadeNome: String,
    val cargoNome: String,
)

data class VotavelSnapshot(val electorId: Long, val nome: String, val unidade: String)

data class CedulaSnapshot(
    val roundId: Long,
    val cargoNome: String,
    val atribuicaoRef: String,
    val restrito: Boolean,
    val votaveis: List<VotavelSnapshot>,
)

data class ResultadoLinhaSnapshot(
    val electorId: Long,
    val nome: String,
    val unidade: String,
    val votos: Int,
)

data class ResultadoSnapshot(
    val roundId: Long,
    val resultVer: Long,
    val cargoNome: String,
    val escrutinioNum: Int,
    val presentes: Int,
    val depositados: Int,
    val limiar: Int,
    val brancos: Int,
    val nulos: Int,
    val abstencoes: Int,
    val eleitoId: Long,
    val desempateIdade: Boolean,
    val linhas: List<ResultadoLinhaSnapshot>,
)

data class VoteTrackerSnapshot(
    val roundId: Long,
    val receiptId: String,
    val pending: Boolean,
    val attempts: Int,
    val statusCode: Int,
    val statusText: String,
    val latencyMs: Long,
    val qrVote: String,
)

data class StatsSnapshot(
    val packetsRx: Long = 0,
    val packetsTx: Long = 0,
    val packetsRelayed: Long = 0,
    val framesRx: Long = 0,
    val framesTx: Long = 0,
    val errors: Long = 0,
    val hasRoundSecrets: Boolean = false,
)

data class LanSnapshot(
    val running: Boolean = false,
    val url: String = "",
    val screenUrl: String = "",
    val boardUrl: String = "",
    val pin: String = "",
    val port: Int = 8090,
    val host: String = "",
)

data class StateSnapshot(
    val role: String = "idle",
    val electionId: String = "",
    val sas: String = "",
    val localName: String = "",
    val pairingUri: String = "",
    val paired: Boolean = false,
    val pendingPairing: PendingPairing? = null,
    val spikeTokens: List<SpikeTokenInfo> = emptyList(),
    val board: BoardManagementSnapshot? = null,
    val lan: LanSnapshot? = null,
    val anuncio: AnuncioSnapshot? = null,
    val cedula: CedulaSnapshot? = null,
    val resultado: ResultadoSnapshot? = null,
    val resultadosHistorico: List<ResultadoSnapshot> = emptyList(),
    val voteTracker: VoteTrackerSnapshot? = null,
    val tokenValidation: TokenValidationSnapshot? = null,
    val rol: List<VotavelSnapshot> = emptyList(),
    val solicitacao: SolicitacaoSnapshot? = null,
    val peers: List<PeerSnapshot> = emptyList(),
    val stats: StatsSnapshot = StatsSnapshot(),
    val logs: List<String> = emptyList(),
)

data class ActionResult(
    val ok: Boolean,
    val error: String = "",
    val qrVote: String = "",
    val issuedToken: String = "",
    val conflito: ConflitoSolicitacaoSnapshot? = null,
    val reportText: String = "",
    val elections: List<ElectionListItem> = emptyList(),
    val atribuicao: AtribuicaoSnapshot? = null,
    val send: List<OutboundPeer> = emptyList(),
    val state: StateSnapshot = StateSnapshot(),
)

data class VectorCheckResult(
    val ok: Boolean,
    val error: String = "",
    val checks: List<String> = emptyList(),
)

/**
 * Ponte JNI direta para `libvotacao_ble.so` (Go `internal/blebridge` + `bleproto` + `store`).
 */
object BleEngine {
    init {
        System.loadLibrary("votacao_ble")
        // O Go no Android não acha o fuso do aparelho (fica em UTC): informa o
        // deslocamento atual para os horários da Mesa saírem em hora local.
        val offsetSegundos = TimeZone.getDefault().getOffset(System.currentTimeMillis()) / 1000
        nativeDispatch(
            JSONObject().put("cmd", "definir_fuso_horario").put("offset_segundos", offsetSegundos).toString()
        )
    }

    @JvmStatic private external fun nativeStartBoard(dataDir: String): String
    @JvmStatic private external fun nativeStartVoter(pairingURI: String): String
    @JvmStatic private external fun nativeConfirmPairing(): String
    @JvmStatic private external fun nativeStop(): String
    @JvmStatic private external fun nativePeerConnected(peerID: String, mtu: Int): String
    @JvmStatic private external fun nativePeerUpdateMTU(peerID: String, mtu: Int): String
    @JvmStatic private external fun nativePeerDisconnected(peerID: String): String
    @JvmStatic private external fun nativeOnFrameReceived(peerID: String, frameBase64: String): String
    @JvmStatic private external fun nativeCastVote(token: String, kind: Int, voteeID: Int): String
    @JvmStatic private external fun nativeTickRetransmit(): String
    @JvmStatic private external fun nativeBoardCloseRound(): String
    @JvmStatic private external fun nativeBoardOpenNextRound(): String
    @JvmStatic private external fun nativeBoardIngestVoteQR(qr: String): String
    @JvmStatic private external fun nativeGetState(): String
    @JvmStatic private external fun nativeVerifyVectors(): String
    @JvmStatic private external fun nativeDispatch(commandJSON: String): String

    fun startBoard(dataDir: String): ActionResult = parseAction(nativeStartBoard(dataDir))
    fun startVoter(pairingUri: String): ActionResult = parseAction(nativeStartVoter(pairingUri))
    fun confirmPairing(): ActionResult = parseAction(nativeConfirmPairing())
    fun stop(): ActionResult = parseAction(nativeStop())
    fun peerConnected(peerId: String, mtu: Int): ActionResult = parseAction(nativePeerConnected(peerId, mtu))
    fun peerUpdateMtu(peerId: String, mtu: Int): ActionResult = parseAction(nativePeerUpdateMTU(peerId, mtu))
    fun peerDisconnected(peerId: String): ActionResult = parseAction(nativePeerDisconnected(peerId))

    fun onFrameReceived(peerId: String, frame: ByteArray): ActionResult {
        val b64 = Base64.encodeToString(frame, Base64.NO_WRAP)
        return parseAction(nativeOnFrameReceived(peerId, b64))
    }

    fun castVote(token: String, kind: Int, voteeId: Int): ActionResult =
        parseAction(nativeCastVote(token, kind, voteeId))

    fun tickRetransmit(): ActionResult = parseAction(nativeTickRetransmit())
    fun boardCloseRound(): ActionResult = parseAction(nativeBoardCloseRound())
    fun boardOpenNextRound(): ActionResult = parseAction(nativeBoardOpenNextRound())
    fun boardIngestVoteQr(qr: String): ActionResult = parseAction(nativeBoardIngestVoteQR(qr))
    fun dispatch(command: JSONObject): ActionResult = parseAction(nativeDispatch(command.toString()))

    fun getState(): StateSnapshot = try {
        parseState(JSONObject(nativeGetState()))
    } catch (_: Exception) {
        StateSnapshot()
    }

    fun verifyVectors(): VectorCheckResult = try {
        val obj = JSONObject(nativeVerifyVectors())
        val checks = mutableListOf<String>()
        val arr = obj.optJSONArray("checks")
        if (arr != null) {
            for (i in 0 until arr.length()) checks.add(arr.optString(i))
        }
        VectorCheckResult(
            ok = obj.optBoolean("ok", false),
            error = obj.optString("error", ""),
            checks = checks,
        )
    } catch (e: Exception) {
        VectorCheckResult(ok = false, error = "Erro JSON vetores: ${e.message}")
    }

    private fun parseAction(rawJson: String): ActionResult = try {
        val obj = JSONObject(rawJson)
        val sends = mutableListOf<OutboundPeer>()
        val sendArr = obj.optJSONArray("send")
        if (sendArr != null) {
            for (i in 0 until sendArr.length()) {
                val item = sendArr.getJSONObject(i)
                val peerId = item.getString("peer_id")
                val framesArr = item.optJSONArray("frames") ?: JSONArray()
                val frames = mutableListOf<ByteArray>()
                for (j in 0 until framesArr.length()) {
                    frames.add(Base64.decode(framesArr.getString(j), Base64.DEFAULT))
                }
                if (frames.isNotEmpty()) {
                    sends.add(OutboundPeer(peerId, frames))
                }
            }
        }
        val elections = mutableListOf<ElectionListItem>()
        obj.optJSONArray("elections")?.let { arr ->
            for (i in 0 until arr.length()) {
                val e = arr.getJSONObject(i)
                elections.add(
                    ElectionListItem(
                        file = e.optString("file"),
                        nome = e.optString("nome"),
                        ambito = e.optString("ambito"),
                        sociedade = e.optString("sociedade"),
                        ano = e.optInt("ano"),
                        aberta = e.optBoolean("aberta"),
                        encerrada = e.optBoolean("encerrada"),
                        votantes = e.optInt("votantes"),
                        operacoes = e.optInt("operacoes"),
                        ativa = e.optBoolean("ativa"),
                        configurada = e.optBoolean("configurada"),
                    )
                )
            }
        }
        val atrib = obj.optJSONObject("atribuicao")?.let { a ->
            val itens = mutableListOf<String>()
            a.optJSONArray("itens")?.let { arr ->
                for (i in 0 until arr.length()) itens.add(arr.optString(i))
            }
            AtribuicaoSnapshot(a.optString("ref"), itens, a.optString("nota", ""))
        }
        ActionResult(
            ok = obj.optBoolean("ok", false),
            error = obj.optString("error", ""),
            qrVote = obj.optString("qr_vote", ""),
            issuedToken = obj.optString("issued_token", ""),
            conflito = obj.optJSONObject("conflito")?.let { c ->
                ConflitoSolicitacaoSnapshot(
                    electorId = c.optLong("elector_id"),
                    nome = c.optString("nome"),
                    localNome = c.optString("local_nome"),
                    credenciadoPorSolicitacaoEm = c.optString("credenciado_por_solicitacao_em"),
                    mensagem = c.optString("mensagem"),
                )
            },
            reportText = obj.optString("report_text", ""),
            elections = elections,
            atribuicao = atrib,
            send = sends,
            state = obj.optJSONObject("state")?.let { parseState(it) } ?: StateSnapshot(),
        )
    } catch (e: Exception) {
        ActionResult(ok = false, error = "Erro JSON motor Go: ${e.message}")
    }

    private fun parseResultado(r: JSONObject): ResultadoSnapshot {
        val linhas = mutableListOf<ResultadoLinhaSnapshot>()
        r.optJSONArray("linhas")?.let { arr ->
            for (i in 0 until arr.length()) {
                val l = arr.getJSONObject(i)
                linhas.add(
                    ResultadoLinhaSnapshot(
                        electorId = l.optLong("elector_id"),
                        nome = l.optString("nome"),
                        unidade = l.optString("unidade"),
                        votos = l.optInt("votos"),
                    )
                )
            }
        }
        return ResultadoSnapshot(
            roundId = r.optLong("round_id"),
            resultVer = r.optLong("result_ver"),
            cargoNome = r.optString("cargo_nome"),
            escrutinioNum = r.optInt("escrutinio_num"),
            presentes = r.optInt("presentes"),
            depositados = r.optInt("depositados"),
            limiar = r.optInt("limiar"),
            brancos = r.optInt("brancos"),
            nulos = r.optInt("nulos"),
            abstencoes = r.optInt("abstencoes"),
            eleitoId = r.optLong("eleito_id"),
            desempateIdade = r.optBoolean("desempate_idade"),
            linhas = linhas,
        )
    }

    private fun parseBoard(b: JSONObject): BoardManagementSnapshot {
        val c = b.getJSONObject("congress")
        val t = b.getJSONObject("termos")
        val q = b.getJSONObject("quorum")
        val locals = mutableListOf<LocalSnapshot>()
        b.optJSONArray("locals")?.let { arr ->
            for (i in 0 until arr.length()) {
                val o = arr.getJSONObject(i)
                locals.add(LocalSnapshot(o.optLong("id"), o.optString("nome")))
            }
        }
        val electors = mutableListOf<ElectorSnapshot>()
        b.optJSONArray("electors")?.let { arr ->
            for (i in 0 until arr.length()) {
                val o = arr.getJSONObject(i)
                electors.add(
                    ElectorSnapshot(
                        id = o.optLong("id"),
                        nome = o.optString("nome"),
                        localNome = o.optString("local_nome"),
                        nato = o.optBoolean("nato"),
                        nascimento = o.optString("nascimento"),
                        credenciado = o.optBoolean("credenciado"),
                        presente = o.optBoolean("presente"),
                        credenciadoPorSolicitacaoEm = o.optString("credenciado_por_solicitacao_em", ""),
                    )
                )
            }
        }
        val positions = mutableListOf<PositionSnapshot>()
        b.optJSONArray("positions")?.let { arr ->
            for (i in 0 until arr.length()) {
                val o = arr.getJSONObject(i)
                positions.add(
                    PositionSnapshot(
                        id = o.optLong("id"),
                        nome = o.optString("nome"),
                        role = o.optString("role"),
                        seq = o.optInt("seq"),
                        status = o.optString("status"),
                        eleitoNome = o.optString("eleito_nome"),
                        ultimoEscrutinio = o.optInt("ultimo_escrutinio"),
                        podeAbrir = o.optBoolean("pode_abrir"),
                        podeProximoTurno = o.optBoolean("pode_proximo_turno"),
                        atribuicaoRef = o.optString("atribuicao_ref"),
                    )
                )
            }
        }
        val solicitacoes = mutableListOf<SolicitacaoFilaSnapshot>()
        b.optJSONArray("solicitacoes")?.let { arr ->
            for (i in 0 until arr.length()) {
                val o = arr.getJSONObject(i)
                solicitacoes.add(
                    SolicitacaoFilaSnapshot(
                        id = o.optLong("id"),
                        electorId = o.optLong("elector_id"),
                        nome = o.optString("nome"),
                        localNome = o.optString("local_nome"),
                        nascimento = o.optString("nascimento"),
                        nato = o.optBoolean("nato"),
                        noRol = o.optBoolean("no_rol"),
                        criadoEm = o.optString("criado_em"),
                    )
                )
            }
        }
        val alertas = mutableListOf<AlertaSolicitacaoSnapshot>()
        b.optJSONArray("alertas_solicitacao")?.let { arr ->
            for (i in 0 until arr.length()) {
                val o = arr.getJSONObject(i)
                alertas.add(
                    AlertaSolicitacaoSnapshot(
                        id = o.optLong("id"),
                        electorId = o.optLong("elector_id"),
                        nome = o.optString("nome"),
                        localNome = o.optString("local_nome"),
                        criadoEm = o.optString("criado_em"),
                    )
                )
            }
        }
        val resumo = b.optJSONObject("resumo_solicitacoes")?.let { r ->
            ResumoSolicitacoesSnapshot(r.optInt("credenciados"), r.optInt("recusadas"), r.optInt("pendentes"))
        } ?: ResumoSolicitacoesSnapshot()
        return BoardManagementSnapshot(
            congress = CongressSnapshot(
                id = c.optLong("id"),
                arquivo = c.optString("arquivo"),
                ambito = c.optString("ambito"),
                sociedade = c.optString("sociedade"),
                nome = c.optString("nome"),
                ano = c.optInt("ano"),
                aberturaDeclarada = c.optBoolean("abertura_declarada"),
                encerrada = c.optBoolean("encerrada"),
            ),
            termos = TerminologiaSnapshot(
                evento = t.optString("evento"),
                votante = t.optString("votante"),
                votantes = t.optString("votantes"),
                credenciamento = t.optString("credenciamento"),
                unidade = t.optString("unidade"),
                usaUnidades = t.optBoolean("usa_unidades"),
            ),
            quorum = QuorumSnapshot(
                ambito = q.optString("ambito"),
                ok = q.optBoolean("ok"),
                presentes = q.optInt("presentes"),
                credenciados = q.optInt("credenciados"),
                rolTotal = q.optInt("rol_total"),
                unidadesTotal = q.optInt("unidades_total"),
                unidadesRepr = q.optInt("unidades_repr"),
                elegiveis = q.optInt("elegiveis"),
                cargosAtivos = q.optInt("cargos_ativos"),
                elegiveisOk = q.optBoolean("elegiveis_ok"),
                tokensEntregues = q.optInt("tokens_entregues"),
                reemissoes = q.optInt("reemissoes"),
            ),
            locals = locals,
            electors = electors,
            positions = positions,
            hasOpenRound = b.optBoolean("has_open_round"),
            canUndo = b.optBoolean("can_undo"),
            lastOpDesc = b.optString("last_op_desc"),
            solicitacoes = solicitacoes,
            solicitacoesAbertas = b.optBoolean("solicitacoes_abertas", true),
            alertasSolicitacao = alertas,
            resumoSolicitacoes = resumo,
        )
    }

    private fun parseState(obj: JSONObject): StateSnapshot {
        val pending = obj.optJSONObject("pending_pairing")?.let { p ->
            PendingPairing(
                electionId = p.optString("election_id"),
                sas = p.optString("sas"),
                entidadeNome = p.optString("entidade_nome"),
                pairingUri = p.optString("pairing_uri"),
            )
        }

        val tokens = mutableListOf<SpikeTokenInfo>()
        obj.optJSONArray("spike_tokens")?.let { arr ->
            for (i in 0 until arr.length()) {
                val t = arr.getJSONObject(i)
                tokens.add(SpikeTokenInfo(t.optLong("elector_id"), t.optString("nome"), t.optString("token")))
            }
        }

        val anuncio = obj.optJSONObject("anuncio")?.let { a ->
            AnuncioSnapshot(
                stateVer = a.optLong("state_ver"),
                electionStatus = a.optInt("election_status"),
                statusLabel = a.optString("status_label"),
                aberturaDeclarada = a.optBoolean("abertura_declarada"),
                solicitacoesAbertas = a.optBoolean("solicitacoes_abertas"),
                foraDoRolPedeUnidade = a.optBoolean("fora_do_rol_pede_unidade"),
                roundId = a.optLong("round_id"),
                escrutinioNum = a.optInt("escrutinio_num"),
                votaramCount = a.optInt("votaram_count"),
                presentesCount = a.optInt("presentes_count"),
                receiptsVer = a.optLong("receipts_ver"),
                resultVer = a.optLong("result_ver"),
                entidadeNome = a.optString("entidade_nome"),
                cargoNome = a.optString("cargo_nome"),
            )
        }

        val cedula = obj.optJSONObject("cedula")?.let { c ->
            val vots = mutableListOf<VotavelSnapshot>()
            c.optJSONArray("votaveis")?.let { arr ->
                for (i in 0 until arr.length()) {
                    val v = arr.getJSONObject(i)
                    vots.add(VotavelSnapshot(v.optLong("elector_id"), v.optString("nome"), v.optString("unidade")))
                }
            }
            CedulaSnapshot(
                roundId = c.optLong("round_id"),
                cargoNome = c.optString("cargo_nome"),
                atribuicaoRef = c.optString("atribuicao_ref"),
                restrito = c.optBoolean("restrito"),
                votaveis = vots,
            )
        }

        val resultado = obj.optJSONObject("resultado")?.let { parseResultado(it) }
        val hist = mutableListOf<ResultadoSnapshot>()
        obj.optJSONArray("resultados_historico")?.let { arr ->
            for (i in 0 until arr.length()) hist.add(parseResultado(arr.getJSONObject(i)))
        }

        val tracker = obj.optJSONObject("vote_tracker")?.let { v ->
            VoteTrackerSnapshot(
                roundId = v.optLong("round_id"),
                receiptId = v.optString("receipt_id"),
                pending = v.optBoolean("pending"),
                attempts = v.optInt("attempts"),
                statusCode = v.optInt("status_code", -1),
                statusText = v.optString("status_text"),
                latencyMs = v.optLong("latency_ms", -1),
                qrVote = v.optString("qr_vote"),
            )
        }

        val tokVal = obj.optJSONObject("token_validation")?.let { tv ->
            TokenValidationSnapshot(
                token = tv.optString("token"),
                pending = tv.optBoolean("pending"),
                resolved = tv.optBoolean("resolved"),
                valid = tv.optBoolean("valid"),
                message = tv.optString("message"),
            )
        }

        val rol = mutableListOf<VotavelSnapshot>()
        obj.optJSONArray("rol")?.let { arr ->
            for (i in 0 until arr.length()) {
                val v = arr.getJSONObject(i)
                rol.add(VotavelSnapshot(v.optLong("elector_id"), v.optString("nome"), v.optString("unidade")))
            }
        }
        val solicitacao = obj.optJSONObject("solicitacao")?.let { sl ->
            SolicitacaoSnapshot(
                electorId = sl.optLong("elector_id"),
                nome = sl.optString("nome"),
                foraDoRol = sl.optBoolean("fora_do_rol"),
                status = sl.optString("status"),
                token = sl.optString("token", ""),
                attempts = sl.optInt("attempts"),
                salva = sl.optString("salva", ""),
            )
        }

        val peers = mutableListOf<PeerSnapshot>()
        obj.optJSONArray("peers")?.let { arr ->
            for (i in 0 until arr.length()) {
                val p = arr.getJSONObject(i)
                peers.add(
                    PeerSnapshot(
                        peerId = p.optString("peer_id"),
                        mtu = p.optInt("mtu", 23),
                        framesRx = p.optLong("frames_rx"),
                        framesTx = p.optLong("frames_tx"),
                    )
                )
            }
        }

        val stats = obj.optJSONObject("stats")?.let { s ->
            StatsSnapshot(
                packetsRx = s.optLong("packets_rx"),
                packetsTx = s.optLong("packets_tx"),
                packetsRelayed = s.optLong("packets_relayed"),
                framesRx = s.optLong("frames_rx"),
                framesTx = s.optLong("frames_tx"),
                errors = s.optLong("errors"),
                hasRoundSecrets = s.optBoolean("has_round_secrets"),
            )
        } ?: StatsSnapshot()

        val logs = mutableListOf<String>()
        obj.optJSONArray("logs")?.let { arr ->
            for (i in 0 until arr.length()) logs.add(arr.optString(i))
        }

        val lan = obj.optJSONObject("lan")?.let { l ->
            LanSnapshot(
                running = l.optBoolean("running", false),
                url = l.optString("url", ""),
                screenUrl = l.optString("screen_url", ""),
                boardUrl = l.optString("board_url", ""),
                pin = l.optString("pin", ""),
                port = l.optInt("port", 8090),
                host = l.optString("host", ""),
            )
        }

        return StateSnapshot(
            role = obj.optString("role", "idle"),
            electionId = obj.optString("election_id", ""),
            sas = obj.optString("sas", ""),
            localName = obj.optString("local_name", ""),
            pairingUri = obj.optString("pairing_uri", ""),
            paired = obj.optBoolean("paired", false),
            pendingPairing = pending,
            spikeTokens = tokens,
            board = obj.optJSONObject("board")?.let { parseBoard(it) },
            lan = lan,
            anuncio = anuncio,
            cedula = cedula,
            resultado = resultado,
            resultadosHistorico = hist,
            voteTracker = tracker,
            tokenValidation = tokVal,
            rol = rol,
            solicitacao = solicitacao,
            peers = peers,
            stats = stats,
            logs = logs,
        )
    }
}
