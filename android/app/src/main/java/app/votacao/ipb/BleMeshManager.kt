package app.votacao.ipb

import android.annotation.SuppressLint
import android.bluetooth.BluetoothAdapter
import android.bluetooth.BluetoothDevice
import android.bluetooth.BluetoothGatt
import android.bluetooth.BluetoothGattCallback
import android.bluetooth.BluetoothGattCharacteristic
import android.bluetooth.BluetoothGattDescriptor
import android.bluetooth.BluetoothGattServer
import android.bluetooth.BluetoothGattServerCallback
import android.bluetooth.BluetoothGattService
import android.bluetooth.BluetoothManager
import android.bluetooth.BluetoothProfile
import android.bluetooth.le.AdvertiseCallback
import android.bluetooth.le.AdvertiseData
import android.bluetooth.le.AdvertiseSettings
import android.bluetooth.le.BluetoothLeAdvertiser
import android.bluetooth.le.BluetoothLeScanner
import android.bluetooth.le.ScanCallback
import android.bluetooth.le.ScanFilter
import android.bluetooth.le.ScanResult
import android.bluetooth.le.ScanSettings
import android.content.Context
import android.location.LocationManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.ParcelUuid
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.text.SimpleDateFormat
import java.util.ArrayDeque
import java.util.Date
import java.util.Locale
import java.util.UUID

/**
 * Gerenciador BLE duplo papel (Central + Peripheral) endurecido para Android 11
 * (API 30) e interoperável com iOS CoreBluetooth:
 * - Advertising enxuto (apenas Service UUID 128-bit = 21 bytes, nunca estoura o
 *   limite de 31B do legacy advertising no Android 11).
 * - GATT Server com CCCD 0x2902 em CHAR_RX (obrigatório para o iOS habilitar Notify).
 * - Filas estritamente serializadas para writeCharacteristic e notifyCharacteristicChanged.
 * - Conexão com TRANSPORT_LE + negociação requestMtu(517) antes de discoverServices.
 */
@SuppressLint("MissingPermission")
class BleMeshManager(
    private val context: Context,
    private val onUpdate: () -> Unit,
) {
    companion object {
        private const val TAG = "VotacaoBleSpike"
        private const val MAX_CENTRAL_PEERS = 4
        private val SERVICE_UUID = UUID.fromString("1B0B0001-766F-7461-6361-6F2D69706231")
        private val CHAR_TX_UUID = UUID.fromString("1B0B0002-766F-7461-6361-6F2D69706231")
        private val CHAR_RX_UUID = UUID.fromString("1B0B0003-766F-7461-6361-6F2D69706231")
        private val CCCD_UUID    = UUID.fromString("00002902-0000-1000-8000-00805f9b34fb")
    }

    private val mainHandler = Handler(Looper.getMainLooper())
    private val bluetoothManager = context.getSystemService(Context.BLUETOOTH_SERVICE) as BluetoothManager
    private val adapter: BluetoothAdapter? get() = bluetoothManager.adapter

    var state: StateSnapshot = BleEngine.getState()
        private set
    var lastError: String = ""
        private set
    var isScanning: Boolean = false
        private set
    var isAdvertising: Boolean = false
        private set
    var vectorCheck: VectorCheckResult? = null
        private set
    var elections: List<ElectionListItem> = emptyList()
        private set
    var limitToOneDirectPeer: Boolean = false
        set(value) {
            field = value
            enforcePeerCapIfNeeded()
            onUpdate()
        }

    private val radioLogs = ArrayDeque<String>()

    // --- Peripheral (GATT Server + Advertiser) ---
    private var gattServer: BluetoothGattServer? = null
    private var advertiser: BluetoothLeAdvertiser? = null
    private var serverCharRx: BluetoothGattCharacteristic? = null
    private val subscribedDevices = LinkedHashMap<String, BluetoothDevice>()
    private val peripheralMtus = HashMap<String, Int>()
    private val notifyQueue = ArrayDeque<Pair<BluetoothDevice, ByteArray>>()
    private var notifyInFlight = false

    // --- Central (Scanner + GATT Client) ---
    private var scanner: BluetoothLeScanner? = null
    private val centralGatts = LinkedHashMap<String, BluetoothGatt>()
    private val centralTxChars = HashMap<String, BluetoothGattCharacteristic>()
    private val centralMtus = HashMap<String, Int>()
    private val centralReady = HashSet<String>()
    private val centralWriteQueues = HashMap<String, ArrayDeque<ByteArray>>()
    private val centralWriteInFlight = HashSet<String>()

    private val retransmitRunnable = object : Runnable {
        override fun run() {
            if (state.role == "idle") return
            val prevVer = state.anuncio?.stateVer
            val prevPres = state.board?.quorum?.presentes
            val res = BleEngine.tickRetransmit()
            val changed = res.send.isNotEmpty() ||
                res.state.anuncio?.stateVer != prevVer ||
                res.state.board?.quorum?.presentes != prevPres
            if (changed) {
                applyAction(res)
            }
            mainHandler.postDelayed(this, 2000L)
        }
    }

    // Automação E2E via Intent extras (`am start ... --es auto_mode ...`)
    private var autoMode = ""
    private var autoExpectedSas = ""
    private var autoToken = ""
    private var autoDupTest = false
    private var autoCloseAfter = 0
    private var autoConfirmedPairing = false
    private var autoSentFirstVote = false
    private var autoLoggedFirstReceipt = false
    private var autoSentDupVote = false
    private var autoLoggedDupReceipt = false
    private var autoLoggedCedula = false
    private var autoLoggedResultado = false
    private var autoScheduledClose = false
    private var autoCloseRunnable: Runnable? = null

    fun startAutomated(
        mode: String,
        expectedSas: String = "",
        token: String = "",
        pairingUri: String = "",
        dupTest: Boolean = false,
        closeAfter: Int = 0,
    ) {
        stop()
        autoMode = mode
        autoExpectedSas = expectedSas
        autoToken = token
        autoDupTest = dupTest
        autoCloseAfter = closeAfter
        autoConfirmedPairing = false
        autoSentFirstVote = false
        autoLoggedFirstReceipt = false
        autoSentDupVote = false
        autoLoggedDupReceipt = false
        autoLoggedCedula = false
        autoLoggedResultado = false
        autoScheduledClose = false

        runVectorCheck()
        vectorCheck?.let { vc ->
            emitSpikeEvent(JSONObject().apply {
                put("device", "android")
                put("event", "VECTORS")
                put("ok", vc.ok)
                put("checks_count", vc.checks.size)
                put("error", vc.error)
            })
        }

        if (mode == "board") {
            startBoard()
            if (state.role == "board") {
                val toks = JSONArray()
                for (t in state.spikeTokens) toks.put(t.token)
                emitSpikeEvent(JSONObject().apply {
                    put("device", "android")
                    put("event", "BOARD_READY")
                    put("sas", state.sas)
                    put("election_id", state.electionId)
                    put("local_name", state.localName)
                    put("pairing_uri", state.pairingUri)
                    put("cedula_count", state.cedula?.votaveis?.size ?: 0)
                    put("tokens", toks)
                })
            }
        } else if (mode == "voter") {
            startVoter(pairingUri)
            emitSpikeEvent(JSONObject().apply {
                put("device", "android")
                put("event", "VOTER_READY")
                put("paired", state.paired)
            })
        }
    }

    private fun emitSpikeEvent(obj: JSONObject) {
        Log.i("SPIKE_EVENT", "SPIKE_EVENT ${obj}")
    }

    private fun peersJson(): JSONArray = JSONArray().apply {
        for (p in state.peers) {
            put(JSONObject().put("id", p.peerId).put("mtu", p.mtu))
        }
    }

    private fun driveAutomationIfNeeded() {
        if (autoMode.isEmpty()) return

        if (autoMode == "board") {
            val an = state.anuncio
            if (autoCloseAfter > 0 && !autoScheduledClose && an != null &&
                an.electionStatus == 1 && an.votaramCount >= autoCloseAfter
            ) {
                autoScheduledClose = true
                emitSpikeEvent(JSONObject().apply {
                    put("device", "android")
                    put("event", "VOTE_INGESTED")
                    put("votaram", an.votaramCount)
                    put("peers", peersJson())
                })
                autoCloseRunnable?.let { mainHandler.removeCallbacks(it) }
                val r = Runnable {
                    if (state.role != "board") return@Runnable
                    boardCloseRound()
                    emitSpikeEvent(JSONObject().apply {
                        put("device", "android")
                        put("event", "ROUND_CLOSED")
                        put("has_round_secrets", state.stats.hasRoundSecrets)
                        put("depositados", state.resultado?.depositados ?: 0)
                        put("eleito_id", state.resultado?.eleitoId ?: 0)
                        put("frames_tx", state.stats.framesTx)
                        put("frames_rx", state.stats.framesRx)
                    })
                }
                autoCloseRunnable = r
                mainHandler.postDelayed(r, 3000L)
            }
            return
        }

        // Modo voter automatizado
        val pending = state.pendingPairing
        if (!state.paired && pending != null && !autoConfirmedPairing) {
            emitSpikeEvent(JSONObject().apply {
                put("device", "android")
                put("event", "DISCOVERED")
                put("sas", pending.sas)
                put("entidade_nome", pending.entidadeNome)
            })
            if (autoExpectedSas.isEmpty() || pending.sas == autoExpectedSas) {
                autoConfirmedPairing = true
                confirmPairing()
            }
            return
        }

        val ced = state.cedula
        if (ced != null && !autoLoggedCedula) {
            autoLoggedCedula = true
            emitSpikeEvent(JSONObject().apply {
                put("device", "android")
                put("event", "CEDULA_RECEIVED")
                put("round_id", ced.roundId)
                put("votaveis_count", ced.votaveis.size)
                put("frames_rx", state.stats.framesRx)
                put("peers", peersJson())
            })
        }

        if (state.paired && ced != null && state.anuncio?.electionStatus == 1 &&
            !autoSentFirstVote && autoToken.length == 4 && ced.votaveis.isNotEmpty()
        ) {
            autoSentFirstVote = true
            val firstCand = ced.votaveis.first()
            castVote(autoToken, 1, firstCand.electorId.toInt())
            emitSpikeEvent(JSONObject().apply {
                put("device", "android")
                put("event", "VOTE_SENT")
                put("phase", "first")
                put("round_id", ced.roundId)
                put("votee_id", firstCand.electorId)
            })
            return
        }

        val tr = state.voteTracker
        if (tr != null && !tr.pending) {
            if (autoSentFirstVote && !autoLoggedFirstReceipt) {
                autoLoggedFirstReceipt = true
                emitSpikeEvent(JSONObject().apply {
                    put("device", "android")
                    put("event", "RECEIPT")
                    put("phase", "first")
                    put("status", tr.statusText)
                    put("latency_ms", tr.latencyMs)
                    put("attempts", tr.attempts)
                    put("peers", peersJson())
                })
                if (autoDupTest && !autoSentDupVote && ced != null && ced.votaveis.isNotEmpty()) {
                    autoSentDupVote = true
                    val lastCand = ced.votaveis.last()
                    castVote(autoToken, 1, lastCand.electorId.toInt())
                    emitSpikeEvent(JSONObject().apply {
                        put("device", "android")
                        put("event", "VOTE_SENT")
                        put("phase", "dup")
                        put("round_id", ced.roundId)
                    })
                }
            } else if (autoSentDupVote && !autoLoggedDupReceipt) {
                autoLoggedDupReceipt = true
                emitSpikeEvent(JSONObject().apply {
                    put("device", "android")
                    put("event", "RECEIPT")
                    put("phase", "dup")
                    put("status", tr.statusText)
                    put("latency_ms", tr.latencyMs)
                    put("attempts", tr.attempts)
                })
            }
        }

        val res = state.resultado
        if (res != null && !autoLoggedResultado) {
            autoLoggedResultado = true
            emitSpikeEvent(JSONObject().apply {
                put("device", "android")
                put("event", "RESULTADO_RECEIVED")
                put("round_id", res.roundId)
                put("depositados", res.depositados)
                put("eleito_id", res.eleitoId)
                put("linhas_count", res.linhas.size)
                put("frames_rx", state.stats.framesRx)
                put("frames_tx", state.stats.framesTx)
            })
        }
    }

    fun isBluetoothEnabled(): Boolean = adapter?.isEnabled == true

    fun isLocationEnabledForScan(): Boolean {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) return true
        val lm = context.getSystemService(Context.LOCATION_SERVICE) as? LocationManager ?: return true
        return lm.isLocationEnabled
    }

    private fun electionsDir(): String = File(context.filesDir, "eleicoes").absolutePath

    fun refreshElections() {
        val res = BleEngine.dispatch(JSONObject().put("cmd", "list_elections").put("data_dir", electionsDir()))
        if (res.ok) {
            elections = res.elections
        }
        onUpdate()
    }

    fun createElection(ambito: String, sociedade: String, nome: String, ano: Int) {
        lastError = ""
        val res = BleEngine.dispatch(
            JSONObject()
                .put("cmd", "create_election")
                .put("data_dir", electionsDir())
                .put("ambito", ambito)
                .put("sociedade", sociedade)
                .put("nome", nome)
                .put("ano", ano)
        )
        applyAction(res)
        if (res.ok) {
            startBluetoothStack()
            refreshElections()
        }
    }

    fun openElection(file: String) {
        lastError = ""
        val res = BleEngine.dispatch(
            JSONObject()
                .put("cmd", "open_election")
                .put("data_dir", electionsDir())
                .put("file", file)
        )
        applyAction(res)
        if (res.ok) startBluetoothStack()
    }

    fun deleteElection(file: String) {
        lastError = ""
        applyAction(
            BleEngine.dispatch(
                JSONObject()
                    .put("cmd", "delete_election")
                    .put("data_dir", electionsDir())
                    .put("file", file)
            )
        )
        refreshElections()
    }

    fun startBoard() {
        lastError = ""
        val dir = File(context.filesDir, "ble-spike").absolutePath
        val res = BleEngine.startBoard(dir)
        applyAction(res)
        if (res.ok) startBluetoothStack()
    }

    fun boardAddElector(nome: String, localNome: String, nato: Boolean, nascimento: String) {
        lastError = ""
        applyAction(
            BleEngine.dispatch(
                JSONObject()
                    .put("cmd", "board_add_elector")
                    .put("nome", nome)
                    .put("local_nome", localNome)
                    .put("nato", nato)
                    .put("nascimento", nascimento)
            )
        )
    }

    /**
     * Credencia pelo rol. Se o nome já entrou por Solicitação de acesso, volta
     * ok=false com `conflito` (ADR-0017): a UI mostra o alerta e oferece reemitir.
     */
    fun boardCredenciar(electorId: Long): ActionResult {
        lastError = ""
        val res = BleEngine.dispatch(JSONObject().put("cmd", "board_credenciar").put("elector_id", electorId))
        applyAction(res)
        if (res.conflito != null) {
            lastError = ""
            onUpdate()
        }
        return res
    }

    // --- Solicitação de acesso (ADR-0017) ---

    fun boardAprovarSolicitacao(id: Long) {
        lastError = ""
        applyAction(BleEngine.dispatch(JSONObject().put("cmd", "board_aprovar_solicitacao").put("solicitacao_id", id)))
    }

    fun boardAprovarSolicitacaoEditada(id: Long, nome: String, localNome: String, nascimento: String, nato: Boolean) {
        lastError = ""
        applyAction(
            BleEngine.dispatch(
                JSONObject()
                    .put("cmd", "board_aprovar_solicitacao_editada")
                    .put("solicitacao_id", id)
                    .put("nome", nome)
                    .put("local_nome", localNome)
                    .put("nascimento", nascimento)
                    .put("nato", nato)
            )
        )
    }

    fun boardRecusarSolicitacao(id: Long) {
        lastError = ""
        applyAction(BleEngine.dispatch(JSONObject().put("cmd", "board_recusar_solicitacao").put("solicitacao_id", id)))
    }

    fun boardDefinirRecebimentoSolicitacoes(aberto: Boolean) {
        lastError = ""
        applyAction(
            BleEngine.dispatch(JSONObject().put("cmd", "board_definir_recebimento_solicitacoes").put("aberto", aberto))
        )
    }

    fun boardDispensarAlertaSolicitacao(alertaId: Long) {
        lastError = ""
        applyAction(
            BleEngine.dispatch(JSONObject().put("cmd", "board_dispensar_alerta_solicitacao").put("alerta_id", alertaId))
        )
    }

    fun voterSolicitarAcesso(electorId: Long) {
        lastError = ""
        applyAction(BleEngine.dispatch(JSONObject().put("cmd", "voter_solicitar_acesso").put("elector_id", electorId)))
    }

    fun voterSolicitarAcessoForaDoRol(nome: String, localNome: String, nascimento: String, nato: Boolean) {
        lastError = ""
        applyAction(
            BleEngine.dispatch(
                JSONObject()
                    .put("cmd", "voter_solicitar_acesso_fora_do_rol")
                    .put("nome", nome)
                    .put("local_nome", localNome)
                    .put("nascimento", nascimento)
                    .put("nato", nato)
            )
        )
    }

    fun voterConsultarSolicitacao() {
        lastError = ""
        applyAction(BleEngine.dispatch(JSONObject().put("cmd", "voter_consultar_solicitacao")))
    }

    /** Retoma o pedido guardado no aparelho (mesma eleição) sem criar outro. */
    fun voterRestaurarSolicitacao(salva: String): Boolean {
        val res = BleEngine.dispatch(
            JSONObject().put("cmd", "voter_restaurar_solicitacao").put("solicitacao_salva", salva)
        )
        if (!res.ok) {
            // Pedido de outra eleição ou ilegível: não é erro para o usuário.
            state = res.state
            onUpdate()
            return false
        }
        applyAction(res)
        return true
    }

    fun boardSetPresente(electorId: Long, presente: Boolean) {
        lastError = ""
        applyAction(
            BleEngine.dispatch(
                JSONObject()
                    .put("cmd", "board_set_presente")
                    .put("elector_id", electorId)
                    .put("presente", presente)
            )
        )
    }

    fun boardReemitirToken(): String {
        lastError = ""
        val res = BleEngine.dispatch(JSONObject().put("cmd", "board_reemitir_token"))
        applyAction(res)
        return if (res.ok) res.issuedToken else ""
    }

    fun boardDeclararAbertura() {
        lastError = ""
        applyAction(BleEngine.dispatch(JSONObject().put("cmd", "board_declarar_abertura")))
    }

    fun boardOpenPosition(positionId: Long) {
        lastError = ""
        applyAction(BleEngine.dispatch(JSONObject().put("cmd", "board_open_position").put("position_id", positionId)))
    }

    fun boardUndoLast() {
        lastError = ""
        applyAction(BleEngine.dispatch(JSONObject().put("cmd", "board_undo_last")))
    }

    fun boardSetEleicaoEncerrada(encerrar: Boolean) {
        lastError = ""
        applyAction(
            BleEngine.dispatch(
                JSONObject().put("cmd", if (encerrar) "board_encerrar_eleicao" else "board_reabrir_eleicao")
            )
        )
    }

    fun boardGenerateReport(): String {
        val res = BleEngine.dispatch(JSONObject().put("cmd", "board_report"))
        return if (res.ok) res.reportText else ""
    }

    fun voterValidateToken(token: String) {
        lastError = ""
        applyAction(BleEngine.dispatch(JSONObject().put("cmd", "voter_validate_token").put("token", token)))
    }

    fun atribuicaoPorRef(ref: String): AtribuicaoSnapshot? {
        val res = BleEngine.dispatch(JSONObject().put("cmd", "atribuicao_por_ref").put("ref", ref))
        return if (res.ok) res.atribuicao else null
    }

    fun startVoter(pairingUri: String) {
        lastError = ""
        val res = BleEngine.startVoter(pairingUri)
        applyAction(res)
        if (res.ok) startBluetoothStack()
    }

    fun confirmPairing() {
        lastError = ""
        applyAction(BleEngine.confirmPairing())
    }

    fun castVote(token: String, kind: Int, voteeId: Int) {
        lastError = ""
        applyAction(BleEngine.castVote(token, kind, voteeId))
    }

    fun boardCloseRound() {
        lastError = ""
        applyAction(BleEngine.boardCloseRound())
    }

    fun boardOpenNextRound() {
        lastError = ""
        applyAction(BleEngine.boardOpenNextRound())
    }

    fun boardIngestVoteQr(qr: String) {
        lastError = ""
        applyAction(BleEngine.boardIngestVoteQr(qr))
    }

    fun runVectorCheck() {
        val res = BleEngine.verifyVectors()
        vectorCheck = res
        logRadio("Autoteste vetores v1: ${if (res.ok) "OK" else "FALHA (${res.error})"}")
        onUpdate()
    }

    fun stop() {
        autoCloseRunnable?.let { mainHandler.removeCallbacks(it) }
        autoCloseRunnable = null
        autoMode = ""
        mainHandler.removeCallbacks(retransmitRunnable)
        stopScan()
        stopAdvertising()

        for (gatt in centralGatts.values) {
            try { gatt.disconnect() } catch (_: Exception) {}
            try { gatt.close() } catch (_: Exception) {}
        }
        centralGatts.clear()
        centralTxChars.clear()
        centralMtus.clear()
        centralReady.clear()
        centralWriteQueues.clear()
        centralWriteInFlight.clear()

        try { gattServer?.close() } catch (_: Exception) {}
        gattServer = null
        serverCharRx = null
        subscribedDevices.clear()
        peripheralMtus.clear()
        notifyQueue.clear()
        notifyInFlight = false

        applyAction(BleEngine.stop())
    }

    fun allLogsText(): String {
        val merged = ArrayList<String>(state.logs.size + radioLogs.size)
        merged.addAll(state.logs)
        merged.addAll(radioLogs)
        merged.sort()
        return merged.joinToString("\n")
    }

    // --- Rede local (Wi-Fi / Navegador / Telão) ---

    fun startLan() {
        lastError = ""
        val host = detectLocalIPv4()
        val res = BleEngine.dispatch(
            JSONObject()
                .put("cmd", "lan_start")
                .put("addr", ":8090")
                .put("host", host)
        )
        applyAction(res)
        if (res.ok && state.lan?.running == true) {
            logRadio("Rede local ativa em ${state.lan?.url}")
        }
    }

    fun stopLan() {
        lastError = ""
        applyAction(BleEngine.dispatch(JSONObject().put("cmd", "lan_stop")))
        logRadio("Rede local desativada")
    }

    private fun detectLocalIPv4(): String {
        var fallback = ""
        val preferred = HashMap<String, String>()
        try {
            val ifaces = java.net.NetworkInterface.getNetworkInterfaces() ?: return ""
            while (ifaces.hasMoreElements()) {
                val nif = ifaces.nextElement()
                if (!nif.isUp || nif.isLoopback) continue
                val addrs = nif.inetAddresses
                while (addrs.hasMoreElements()) {
                    val addr = addrs.nextElement()
                    if (addr is java.net.Inet4Address && !addr.isLoopbackAddress) {
                        val ip = addr.hostAddress ?: continue
                        if (ip.startsWith("169.254.") || ip.startsWith("127.")) continue
                        preferred[nif.name] = ip
                        if (fallback.isEmpty()) fallback = ip
                    }
                }
            }
        } catch (_: Exception) {
            return ""
        }
        val order = listOf("wlan0", "ap0", "swlan0", "wlan1", "eth0")
        for (k in order) {
            preferred[k]?.let { return it }
        }
        preferred.entries.firstOrNull { it.key.startsWith("wlan") || it.key.startsWith("ap") }?.let {
            return it.value
        }
        return fallback
    }

    // --- Stack BLE ---

    private fun startBluetoothStack() {
        val bt = adapter
        if (bt == null || !bt.isEnabled) {
            lastError = "Ligue o Bluetooth antes de iniciar."
            logRadio(lastError)
            onUpdate()
            return
        }
        if (!isLocationEnabledForScan()) {
            logRadio("AVISO Android 11: ative a Localização (GPS) para o scan BLE enxergar o iPhone!")
        }

        startGattServer()
        startAdvertising()
        startScan()

        mainHandler.removeCallbacks(retransmitRunnable)
        mainHandler.postDelayed(retransmitRunnable, 2000L)
        onUpdate()
    }

    private fun startGattServer() {
        val server = bluetoothManager.openGattServer(context, gattServerCallback)
        if (server == null) {
            lastError = "Falha ao abrir BluetoothGattServer."
            logRadio(lastError)
            return
        }
        gattServer = server

        val service = BluetoothGattService(SERVICE_UUID, BluetoothGattService.SERVICE_TYPE_PRIMARY)
        val charTx = BluetoothGattCharacteristic(
            CHAR_TX_UUID,
            BluetoothGattCharacteristic.PROPERTY_WRITE or BluetoothGattCharacteristic.PROPERTY_WRITE_NO_RESPONSE,
            BluetoothGattCharacteristic.PERMISSION_WRITE,
        )
        val charRx = BluetoothGattCharacteristic(
            CHAR_RX_UUID,
            BluetoothGattCharacteristic.PROPERTY_NOTIFY,
            BluetoothGattCharacteristic.PERMISSION_READ,
        )
        val cccd = BluetoothGattDescriptor(
            CCCD_UUID,
            BluetoothGattDescriptor.PERMISSION_READ or BluetoothGattDescriptor.PERMISSION_WRITE,
        )
        charRx.addDescriptor(cccd)
        serverCharRx = charRx

        service.addCharacteristic(charTx)
        service.addCharacteristic(charRx)
        server.addService(service)
        logRadio("GATT Server iniciado com SERVICE + TX + RX + CCCD")
    }

    private fun startAdvertising() {
        val adv = adapter?.bluetoothLeAdvertiser
        if (adv == null) {
            logRadio("Aparelho sem BluetoothLeAdvertiser (atuando apenas como Central)")
            return
        }
        advertiser = adv
        val settings = AdvertiseSettings.Builder()
            .setAdvertiseMode(AdvertiseSettings.ADVERTISE_MODE_LOW_LATENCY)
            .setTxPowerLevel(AdvertiseSettings.ADVERTISE_TX_POWER_HIGH)
            .setConnectable(true)
            .setTimeout(0)
            .build()
        // Apenas 128-bit Service UUID (21B): sempre cabe no limite de 31B do Android 11.
        val data = AdvertiseData.Builder()
            .setIncludeDeviceName(false)
            .setIncludeTxPowerLevel(false)
            .addServiceUuid(ParcelUuid(SERVICE_UUID))
            .build()
        val scanResp = AdvertiseData.Builder()
            .setIncludeDeviceName(false)
            .build()
        adv.startAdvertising(settings, data, scanResp, advertiseCallback)
    }

    private fun stopAdvertising() {
        try { advertiser?.stopAdvertising(advertiseCallback) } catch (_: Exception) {}
        advertiser = null
        isAdvertising = false
    }

    private fun startScan() {
        val sc = adapter?.bluetoothLeScanner
        if (sc == null) {
            logRadio("BluetoothLeScanner indisponível")
            return
        }
        scanner = sc
        val filter = ScanFilter.Builder()
            .setServiceUuid(ParcelUuid(SERVICE_UUID))
            .build()
        val settings = ScanSettings.Builder()
            .setScanMode(ScanSettings.SCAN_MODE_LOW_LATENCY)
            .build()
        sc.startScan(listOf(filter), settings, scanCallback)
        isScanning = true
        logRadio("Scan BLE iniciado (LOW_LATENCY)")
    }

    private fun stopScan() {
        try { scanner?.stopScan(scanCallback) } catch (_: Exception) {}
        scanner = null
        isScanning = false
    }

    // --- Callbacks Advertising & Scan ---

    private val advertiseCallback = object : AdvertiseCallback() {
        override fun onStartSuccess(settingsInEffect: AdvertiseSettings?) {
            mainHandler.post {
                isAdvertising = true
                logRadio("Advertising BLE ativo (Service UUID votacao-ipb)")
                onUpdate()
            }
        }

        override fun onStartFailure(errorCode: Int) {
            mainHandler.post {
                isAdvertising = false
                lastError = "Falha Advertising BLE (código $errorCode)"
                logRadio(lastError)
                onUpdate()
            }
        }
    }

    private val scanCallback = object : ScanCallback() {
        override fun onScanResult(callbackType: Int, result: ScanResult) {
            mainHandler.post {
                if (state.role == "idle") return@post
                val device = result.device ?: return@post
                val addr = device.address ?: return@post
                if (centralGatts.containsKey(addr)) return@post
                val cap = if (state.role == "board" && limitToOneDirectPeer) 1 else MAX_CENTRAL_PEERS
                if (isAtDirectPeerCap() || centralGatts.size >= cap) return@post

                val advName = result.scanRecord?.deviceName ?: device.name ?: "par-ble"
                logRadio("Descoberto $advName ($addr) RSSI=${result.rssi} -> conectando...")
                val gatt = device.connectGatt(context, false, centralGattCallback, BluetoothDevice.TRANSPORT_LE)
                if (gatt != null) {
                    centralGatts[addr] = gatt
                    centralMtus[addr] = 23
                }
            }
        }

        override fun onScanFailed(errorCode: Int) {
            mainHandler.post {
                isScanning = false
                lastError = "Falha Scan BLE (código $errorCode)"
                logRadio(lastError)
                onUpdate()
            }
        }
    }

    // --- Callback Peripheral (GATT Server) ---

    private val gattServerCallback = object : BluetoothGattServerCallback() {
        override fun onConnectionStateChange(device: BluetoothDevice, status: Int, newState: Int) {
            mainHandler.post {
                val addr = device.address
                if (newState == BluetoothProfile.STATE_CONNECTED) {
                    logRadio("Central conectou no GATT Server: $addr")
                } else if (newState == BluetoothProfile.STATE_DISCONNECTED) {
                    val wasSub = subscribedDevices.remove(addr) != null
                    peripheralMtus.remove(addr)
                    val iter = notifyQueue.iterator()
                    while (iter.hasNext()) {
                        if (iter.next().first.address == addr) iter.remove()
                    }
                    notifyInFlight = false
                    logRadio("Central desconectou do GATT Server: $addr")
                    if (wasSub) {
                        applyAction(BleEngine.peerDisconnected("P-$addr"))
                    }
                    drainNotifyQueue()
                }
            }
        }

        override fun onMtuChanged(device: BluetoothDevice, mtu: Int) {
            mainHandler.post {
                val addr = device.address
                peripheralMtus[addr] = mtu
                logRadio("Server onMtuChanged $addr: MTU=$mtu")
                if (subscribedDevices.containsKey(addr)) {
                    applyAction(BleEngine.peerUpdateMtu("P-$addr", mtu))
                }
            }
        }

        override fun onDescriptorWriteRequest(
            device: BluetoothDevice,
            requestId: Int,
            descriptor: BluetoothGattDescriptor,
            preparedWrite: Boolean,
            responseNeeded: Boolean,
            offset: Int,
            value: ByteArray?,
        ) {
            mainHandler.post {
                if (responseNeeded) {
                    gattServer?.sendResponse(device, requestId, BluetoothGatt.GATT_SUCCESS, offset, value)
                }
                if (descriptor.uuid != CCCD_UUID) return@post
                val addr = device.address
                val enabled = value != null && value.contentEquals(BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE)
                if (enabled) {
                    if (isAtDirectPeerCap() && !subscribedDevices.containsKey(addr)) {
                        logRadio("Modo multi-hop (1 par): ignorando inscrição extra de $addr")
                        return@post
                    }
                    subscribedDevices[addr] = device
                    val mtu = peripheralMtus[addr] ?: 23
                    logRadio("Central inscrito em CHAR_RX: $addr (MTU=$mtu)")
                    applyAction(BleEngine.peerConnected("P-$addr", mtu))
                } else {
                    if (subscribedDevices.remove(addr) != null) {
                        logRadio("Central desinscrito de CHAR_RX: $addr")
                        applyAction(BleEngine.peerDisconnected("P-$addr"))
                    }
                }
            }
        }

        override fun onCharacteristicWriteRequest(
            device: BluetoothDevice,
            requestId: Int,
            characteristic: BluetoothGattCharacteristic,
            preparedWrite: Boolean,
            responseNeeded: Boolean,
            offset: Int,
            value: ByteArray?,
        ) {
            mainHandler.post {
                if (responseNeeded) {
                    gattServer?.sendResponse(device, requestId, BluetoothGatt.GATT_SUCCESS, offset, value)
                }
                if (characteristic.uuid != CHAR_TX_UUID || value == null || value.isEmpty()) return@post
                applyAction(BleEngine.onFrameReceived("P-${device.address}", value))
            }
        }

        override fun onNotificationSent(device: BluetoothDevice, status: Int) {
            mainHandler.post {
                notifyInFlight = false
                if (status != BluetoothGatt.GATT_SUCCESS) {
                    logRadio("Aviso onNotificationSent ${device.address}: status=$status")
                }
                drainNotifyQueue()
            }
        }
    }

    // --- Callback Central (GATT Client) ---

    private val centralGattCallback = object : BluetoothGattCallback() {
        override fun onConnectionStateChange(gatt: BluetoothGatt, status: Int, newState: Int) {
            mainHandler.post {
                val addr = gatt.device.address
                if (status == BluetoothGatt.GATT_SUCCESS && newState == BluetoothProfile.STATE_CONNECTED) {
                    logRadio("Conectado (Central) a $addr; solicitando MTU 517...")
                    val okMtu = gatt.requestMtu(517)
                    if (!okMtu) {
                        gatt.discoverServices()
                    }
                } else {
                    logRadio("Desconectado (Central) $addr (status=$status, state=$newState)")
                    val wasReady = centralReady.remove(addr)
                    centralGatts.remove(addr)
                    centralTxChars.remove(addr)
                    centralMtus.remove(addr)
                    centralWriteQueues.remove(addr)
                    centralWriteInFlight.remove(addr)
                    try { gatt.close() } catch (_: Exception) {}
                    if (wasReady) {
                        applyAction(BleEngine.peerDisconnected("C-$addr"))
                    }
                }
            }
        }

        override fun onMtuChanged(gatt: BluetoothGatt, mtu: Int, status: Int) {
            mainHandler.post {
                val addr = gatt.device.address
                val negotiated = if (status == BluetoothGatt.GATT_SUCCESS) mtu else 23
                centralMtus[addr] = negotiated
                logRadio("Central MTU negociado com $addr: $negotiated (status=$status)")
                if (centralReady.contains(addr)) {
                    applyAction(BleEngine.peerUpdateMtu("C-$addr", negotiated))
                } else {
                    gatt.discoverServices()
                }
            }
        }

        override fun onServicesDiscovered(gatt: BluetoothGatt, status: Int) {
            mainHandler.post {
                val addr = gatt.device.address
                if (status != BluetoothGatt.GATT_SUCCESS) {
                    logRadio("Erro discoverServices em $addr: status=$status")
                    gatt.disconnect()
                    return@post
                }
                val svc = gatt.getService(SERVICE_UUID)
                val tx = svc?.getCharacteristic(CHAR_TX_UUID)
                val rx = svc?.getCharacteristic(CHAR_RX_UUID)
                if (tx == null || rx == null) {
                    logRadio("Características TX/RX ausentes em $addr")
                    gatt.disconnect()
                    return@post
                }
                centralTxChars[addr] = tx
                gatt.setCharacteristicNotification(rx, true)
                val cccd = rx.getDescriptor(CCCD_UUID)
                if (cccd != null) {
                    writeDescriptorCompat(gatt, cccd, BluetoothGattDescriptor.ENABLE_NOTIFICATION_VALUE)
                } else {
                    markCentralReady(addr)
                }
            }
        }

        override fun onDescriptorWrite(gatt: BluetoothGatt, descriptor: BluetoothGattDescriptor, status: Int) {
            mainHandler.post {
                val addr = gatt.device.address
                if (status != BluetoothGatt.GATT_SUCCESS) {
                    logRadio("Erro CCCD Notify em $addr: status=$status")
                    gatt.disconnect()
                    return@post
                }
                markCentralReady(addr)
            }
        }

        override fun onCharacteristicWrite(
            gatt: BluetoothGatt,
            characteristic: BluetoothGattCharacteristic,
            status: Int,
        ) {
            mainHandler.post {
                val addr = gatt.device.address
                centralWriteInFlight.remove(addr)
                if (status != BluetoothGatt.GATT_SUCCESS) {
                    logRadio("Erro writeCharacteristic em $addr: status=$status")
                }
                drainCentralWriteQueue(addr)
            }
        }

        // Android 11 (API 30) e 12 (API 31..32)
        @Deprecated("Necessário para Android 11 / API 30")
        override fun onCharacteristicChanged(gatt: BluetoothGatt, characteristic: BluetoothGattCharacteristic) {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) return
            val data = characteristic.value?.copyOf() ?: return
            if (data.isEmpty()) return
            mainHandler.post {
                if (characteristic.uuid == CHAR_RX_UUID) {
                    applyAction(BleEngine.onFrameReceived("C-${gatt.device.address}", data))
                }
            }
        }

        // Android 13+ (API 33+)
        override fun onCharacteristicChanged(
            gatt: BluetoothGatt,
            characteristic: BluetoothGattCharacteristic,
            value: ByteArray,
        ) {
            if (value.isEmpty()) return
            val copy = value.copyOf()
            mainHandler.post {
                if (characteristic.uuid == CHAR_RX_UUID) {
                    applyAction(BleEngine.onFrameReceived("C-${gatt.device.address}", copy))
                }
            }
        }
    }

    private fun markCentralReady(addr: String) {
        if (centralReady.contains(addr)) return
        centralReady.add(addr)
        val mtu = centralMtus[addr] ?: 23
        logRadio("Link Central pronto: $addr (MTU=$mtu)")
        applyAction(BleEngine.peerConnected("C-$addr", mtu))
    }

    // --- Despacho de frames gerados pelo motor Go ---

    private fun applyAction(res: ActionResult) {
        state = res.state
        if (!res.ok && res.error.isNotEmpty()) {
            lastError = res.error
            Log.e(TAG, "Erro motor Go: ${res.error}")
        }
        for (target in res.send) {
            enqueueOutbound(target.peerId, target.frames)
        }
        enforcePeerCapIfNeeded()
        onUpdate()
        driveAutomationIfNeeded()
    }

    private fun isAtDirectPeerCap(): Boolean =
        state.role == "board" && limitToOneDirectPeer && state.peers.isNotEmpty()

    private fun enforcePeerCapIfNeeded() {
        if (state.role != "board") return
        if (isAtDirectPeerCap()) {
            if (isScanning) {
                stopScan()
                logRadio("Modo multi-hop (1 par): scan pausado")
            }
            if (isAdvertising) {
                stopAdvertising()
                logRadio("Modo multi-hop (1 par): advertising pausado")
            }
        } else {
            if (!isAdvertising) startAdvertising()
            if (!isScanning) startScan()
        }
    }

    private fun enqueueOutbound(peerId: String, frames: List<ByteArray>) {
        if (peerId.startsWith("C-")) {
            val addr = peerId.removePrefix("C-")
            val q = centralWriteQueues.getOrPut(addr) { ArrayDeque() }
            q.addAll(frames)
            drainCentralWriteQueue(addr)
        } else if (peerId.startsWith("P-")) {
            val addr = peerId.removePrefix("P-")
            val dev = subscribedDevices[addr] ?: return
            for (f in frames) {
                notifyQueue.addLast(dev to f)
            }
            drainNotifyQueue()
        }
    }

    private fun drainCentralWriteQueue(addr: String) {
        if (centralWriteInFlight.contains(addr)) return
        val gatt = centralGatts[addr] ?: return
        val tx = centralTxChars[addr] ?: return
        val q = centralWriteQueues[addr] ?: return
        if (q.isEmpty()) return

        val frame = q.removeFirst()
        centralWriteInFlight.add(addr)
        val ok = writeCharacteristicCompat(gatt, tx, frame)
        if (!ok) {
            centralWriteInFlight.remove(addr)
            logRadio("writeCharacteristic retornou false para $addr")
        }
    }

    private fun drainNotifyQueue() {
        if (notifyInFlight) return
        val server = gattServer ?: return
        val rx = serverCharRx ?: return
        while (notifyQueue.isNotEmpty()) {
            val (dev, frame) = notifyQueue.removeFirst()
            if (!subscribedDevices.containsKey(dev.address)) continue
            notifyInFlight = true
            val ok = notifyCharacteristicCompat(server, dev, rx, frame)
            if (ok) {
                return
            } else {
                notifyInFlight = false
                logRadio("notifyCharacteristicChanged retornou false para ${dev.address}")
            }
        }
    }

    // --- Compatibilidade API 26..30 (Android 11) vs API 33+ ---

    @Suppress("DEPRECATION")
    private fun writeDescriptorCompat(gatt: BluetoothGatt, desc: BluetoothGattDescriptor, value: ByteArray) {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            gatt.writeDescriptor(desc, value)
        } else {
            desc.value = value
            gatt.writeDescriptor(desc)
        }
    }

    @Suppress("DEPRECATION")
    private fun writeCharacteristicCompat(
        gatt: BluetoothGatt,
        char: BluetoothGattCharacteristic,
        value: ByteArray,
    ): Boolean {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            gatt.writeCharacteristic(char, value, BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT) ==
                BluetoothGatt.GATT_SUCCESS
        } else {
            char.writeType = BluetoothGattCharacteristic.WRITE_TYPE_DEFAULT
            char.value = value
            gatt.writeCharacteristic(char)
        }
    }

    @Suppress("DEPRECATION")
    private fun notifyCharacteristicCompat(
        server: BluetoothGattServer,
        device: BluetoothDevice,
        char: BluetoothGattCharacteristic,
        value: ByteArray,
    ): Boolean {
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            server.notifyCharacteristicChanged(device, char, false, value) == BluetoothGatt.GATT_SUCCESS
        } else {
            char.value = value
            server.notifyCharacteristicChanged(device, char, false)
        }
    }

    private fun logRadio(msg: String) {
        val ts = SimpleDateFormat("HH:mm:ss", Locale.US).format(Date())
        val line = "$ts [Android-BLE] $msg"
        if (radioLogs.size >= 200) radioLogs.removeFirst()
        radioLogs.addLast(line)
        Log.i(TAG, msg)
    }
}
