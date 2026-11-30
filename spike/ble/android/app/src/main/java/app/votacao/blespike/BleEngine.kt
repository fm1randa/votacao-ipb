package app.votacao.blespike

import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject

data class OutboundPeer(val peerId: String, val frames: List<ByteArray>)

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

data class StateSnapshot(
    val role: String = "idle",
    val electionId: String = "",
    val sas: String = "",
    val localName: String = "",
    val pairingUri: String = "",
    val paired: Boolean = false,
    val pendingPairing: PendingPairing? = null,
    val spikeTokens: List<SpikeTokenInfo> = emptyList(),
    val anuncio: AnuncioSnapshot? = null,
    val cedula: CedulaSnapshot? = null,
    val resultado: ResultadoSnapshot? = null,
    val voteTracker: VoteTrackerSnapshot? = null,
    val peers: List<PeerSnapshot> = emptyList(),
    val stats: StatsSnapshot = StatsSnapshot(),
    val logs: List<String> = emptyList(),
)

data class ActionResult(
    val ok: Boolean,
    val error: String = "",
    val qrVote: String = "",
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
        ActionResult(
            ok = obj.optBoolean("ok", false),
            error = obj.optString("error", ""),
            qrVote = obj.optString("qr_vote", ""),
            send = sends,
            state = obj.optJSONObject("state")?.let { parseState(it) } ?: StateSnapshot(),
        )
    } catch (e: Exception) {
        ActionResult(ok = false, error = "Erro JSON motor Go: ${e.message}")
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

        val resultado = obj.optJSONObject("resultado")?.let { r ->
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
            ResultadoSnapshot(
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

        return StateSnapshot(
            role = obj.optString("role", "idle"),
            electionId = obj.optString("election_id", ""),
            sas = obj.optString("sas", ""),
            localName = obj.optString("local_name", ""),
            pairingUri = obj.optString("pairing_uri", ""),
            paired = obj.optBoolean("paired", false),
            pendingPairing = pending,
            spikeTokens = tokens,
            anuncio = anuncio,
            cedula = cedula,
            resultado = resultado,
            voteTracker = tracker,
            peers = peers,
            stats = stats,
            logs = logs,
        )
    }
}
