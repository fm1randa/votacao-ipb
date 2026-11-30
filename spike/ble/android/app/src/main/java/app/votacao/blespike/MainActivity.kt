package app.votacao.blespike

import android.Manifest
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.text.InputType
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import android.widget.ArrayAdapter
import android.widget.Button
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.RadioButton
import android.widget.RadioGroup
import android.widget.ScrollView
import android.widget.Spinner
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AppCompatActivity
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter

/**
 * UI enxuta em português para o spike físico BLE (Android 11 ↔ iOS 27).
 * Permite operar o mesmo APK como Mesa (Autoridade SQLite) ou Delegado/Relay.
 */
class MainActivity : AppCompatActivity() {
    companion object {
        private const val REQ_BLE_PERMS = 42
        private val VERDE_IPB = Color.parseColor("#005941")
        private val VERDE_ESCURO = Color.parseColor("#004230")
        private val FUNDO_CARTAO = Color.parseColor("#F3F6F5")
        private val BORDA = Color.parseColor("#D5DFDC")
    }

    private lateinit var ble: BleMeshManager
    private lateinit var rootContainer: LinearLayout

    private var activeTab = 0 // 0 = Operação, 1 = Malha & Logs
    private var pendingAction: (() -> Unit)? = null

    // Estado local dos inputs para sobreviver a re-renders sem perder digitação
    private var savedPairingUri = ""
    private var savedToken = ""
    private var savedVoteKind = 1
    private var savedVoteeIndex = 0
    private var savedQrIngest = ""

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O_MR1) {
            setShowWhenLocked(true)
            setTurnScreenOn(true)
        }
        ble = BleMeshManager(this) { render() }

        rootContainer = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(Color.WHITE)
        }
        setContentView(rootContainer)
        render()
        handleAutomationIntent(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleAutomationIntent(intent)
    }

    private fun handleAutomationIntent(intent: Intent?) {
        val mode = intent?.getStringExtra("auto_mode") ?: return
        if (mode == "stop") {
            ble.stop()
            return
        }
        if (mode != "board" && mode != "voter") return
        val sas = intent.getStringExtra("auto_sas") ?: ""
        val token = intent.getStringExtra("auto_token") ?: ""
        val uri = intent.getStringExtra("auto_uri") ?: ""
        val dup = intent.getBooleanExtra("auto_dup_test", false)
        val closeAfter = intent.getIntExtra("auto_close_after", 0)
        ensurePermissionsThen {
            ble.startAutomated(
                mode = mode,
                expectedSas = sas,
                token = token,
                pairingUri = uri,
                dupTest = dup,
                closeAfter = closeAfter,
            )
        }
    }

    override fun onDestroy() {
        ble.stop()
        super.onDestroy()
    }

    private fun requiredPermissions(): Array<String> =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            arrayOf(
                Manifest.permission.BLUETOOTH_SCAN,
                Manifest.permission.BLUETOOTH_CONNECT,
                Manifest.permission.BLUETOOTH_ADVERTISE,
            )
        } else {
            // Android 11 (API 30) exige ACCESS_FINE_LOCATION para scan BLE
            arrayOf(Manifest.permission.ACCESS_FINE_LOCATION)
        }

    private fun hasAllPermissions(): Boolean = requiredPermissions().all {
        ContextCompat.checkSelfPermission(this, it) == PackageManager.PERMISSION_GRANTED
    }

    private fun ensurePermissionsThen(action: () -> Unit) {
        if (hasAllPermissions()) {
            action()
        } else {
            pendingAction = action
            ActivityCompat.requestPermissions(this, requiredPermissions(), REQ_BLE_PERMS)
        }
    }

    override fun onRequestPermissionsResult(
        requestCode: Int,
        permissions: Array<out String>,
        grantResults: IntArray,
    ) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == REQ_BLE_PERMS) {
            if (hasAllPermissions()) {
                pendingAction?.invoke()
            } else {
                toast("Permissões Bluetooth/Localização são obrigatórias para o spike BLE.")
            }
            pendingAction = null
            render()
        }
    }

    // --- Renderização reativa ---

    private fun render() {
        val st = ble.state
        if (st.role == "idle") {
            window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        } else {
            window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        }

        rootContainer.removeAllViews()
        rootContainer.addView(buildTopBar(st))

        if (st.role == "idle") {
            rootContainer.addView(wrapScroll(buildIdleView()))
        } else {
            rootContainer.addView(buildTabBar(st))
            val content = when {
                activeTab == 1 -> buildMeshLogsView(st)
                st.role == "board" -> buildBoardView(st)
                else -> buildVoterView(st)
            }
            rootContainer.addView(wrapScroll(content))
        }
    }

    private fun buildTopBar(st: StateSnapshot): View {
        val bar = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(VERDE_ESCURO)
            setPadding(dp(16), dp(36), dp(16), dp(12))
        }

        val row = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        val title = TextView(this).apply {
            text = if (st.role == "idle") {
                "Votação IPB · BLE Spike"
            } else {
                val papel = if (st.role == "board") "MESA" else "DELEGADO / RELAY"
                val sasTxt = if (st.sas.isNotEmpty()) " · SAS ${st.sas}" else ""
                "$papel$sasTxt"
            }
            setTextColor(Color.WHITE)
            textSize = 17f
            setTypeface(null, Typeface.BOLD)
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        }
        row.addView(title)

        if (st.role != "idle") {
            val stopBtn = Button(this).apply {
                text = "Parar"
                setTextColor(Color.WHITE)
                setBackgroundColor(Color.parseColor("#B71C1C"))
                setPadding(dp(12), dp(4), dp(12), dp(4))
                setOnClickListener { ble.stop() }
            }
            row.addView(stopBtn)
        }
        bar.addView(row)

        if (st.role != "idle") {
            val sub = TextView(this).apply {
                val scanTxt = if (ble.isScanning) "scan ON" else "scan OFF"
                val advTxt = if (ble.isAdvertising) "adv ON" else "adv OFF"
                text = "Pares: ${st.peers.size} · $scanTxt · $advTxt · Android ${Build.VERSION.RELEASE} (API ${Build.VERSION.SDK_INT})"
                setTextColor(Color.parseColor("#D8F3EA"))
                textSize = 12f
                setPadding(0, dp(4), 0, 0)
            }
            bar.addView(sub)
        }
        return bar
    }

    private fun buildTabBar(st: StateSnapshot): View {
        val bar = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(dp(12), dp(8), dp(12), dp(4))
        }
        val opLabel = if (st.role == "board") "Mesa" else "Delegado / Relay"
        val tab0 = makeTabButton(opLabel, activeTab == 0) { activeTab = 0; render() }
        val tab1 = makeTabButton("Malha & Logs (${st.peers.size})", activeTab == 1) { activeTab = 1; render() }
        bar.addView(tab0)
        bar.addView(tab1)
        return bar
    }

    private fun makeTabButton(label: String, selected: Boolean, onClick: () -> Unit): Button =
        Button(this).apply {
            text = label
            textSize = 13f
            setTextColor(if (selected) Color.WHITE else VERDE_ESCURO)
            setBackgroundColor(if (selected) VERDE_IPB else FUNDO_CARTAO)
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                setMargins(dp(4), 0, dp(4), 0)
            }
            setOnClickListener { onClick() }
        }

    // --- Tela inicial ---

    private fun buildIdleView(): LinearLayout {
        val col = makeColumn()

        col.addView(makeTitle("Spike Fase 2 — BLE Mesh (v1)"))
        col.addView(makeSubtext("Teste físico Android 11 ↔ iOS 27 100% offline sobre o motor Go único (SQLite + X25519 + Ed25519)."))

        if (!ble.isBluetoothEnabled()) {
            col.addView(makeWarningBanner("Bluetooth está desligado. Ligue o Bluetooth nas configurações."))
        }
        if (!ble.isLocationEnabledForScan()) {
            val box = makeCard()
            box.addView(makeWarningBanner("Android 11 exige a Localização (GPS) ligada para o scan BLE descobrir o iPhone!"))
            box.addView(makeSecondaryButton("Abrir configurações de Localização") {
                startActivity(Intent(Settings.ACTION_LOCATION_SOURCE_SETTINGS))
            })
            col.addView(box)
        }

        col.addView(makePrimaryButton("Iniciar como Mesa (Autoridade)") {
            ensurePermissionsThen { ble.startBoard() }
        })

        val uriInput = EditText(this).apply {
            hint = "URI de pareamento (opcional — vazio = descoberta SAS)"
            setText(savedPairingUri)
            textSize = 13f
        }
        col.addView(uriInput)

        col.addView(makeSecondaryButton("Iniciar como Delegado / Relay") {
            savedPairingUri = uriInput.text.toString().trim()
            ensurePermissionsThen { ble.startVoter(savedPairingUri) }
        })

        col.addView(makeSecondaryButton("Executar autoteste vectors_v1.json") {
            ble.runVectorCheck()
        })

        ble.vectorCheck?.let { vc ->
            val card = makeCard()
            card.addView(TextView(this).apply {
                text = if (vc.ok) "Vetores v1: TODOS APROVADOS" else "Falha: ${vc.error}"
                setTextColor(if (vc.ok) VERDE_IPB else Color.RED)
                setTypeface(null, Typeface.BOLD)
            })
            for (c in vc.checks) {
                card.addView(makeSubtext("• $c"))
            }
            col.addView(card)
        }

        if (ble.lastError.isNotEmpty()) {
            col.addView(makeErrorText(ble.lastError))
        }
        return col
    }

    // --- Visão Mesa ---

    private fun buildBoardView(st: StateSnapshot): LinearLayout {
        val col = makeColumn()
        if (ble.lastError.isNotEmpty()) col.addView(makeErrorText(ble.lastError))

        st.anuncio?.let { an ->
            val card = makeCard()
            card.addView(makeTitle(an.entidadeNome))
            card.addView(makeSubtext("${an.cargoNome} · ${an.escrutinioNum}º escrutínio · ${an.statusLabel} (v${an.stateVer})"))
            card.addView(TextView(this).apply {
                text = "${an.votaramCount} / ${an.presentesCount} votaram"
                textSize = 22f
                setTextColor(VERDE_IPB)
                setTypeface(null, Typeface.BOLD)
                setPadding(0, dp(6), 0, dp(4))
            })
            if (an.electionStatus == 1) {
                card.addView(makeSubtext("ADR-0001: sem placar parcial enquanto o escrutínio estiver aberto."))
            }
            col.addView(card)

            if (an.electionStatus == 1) {
                col.addView(makePrimaryButton("Encerrar escrutínio (publicar resultado)") {
                    ble.boardCloseRound()
                })
            } else {
                col.addView(makePrimaryButton("Abrir próximo escrutínio") {
                    ble.boardOpenNextRound()
                })
            }
        }

        if (st.pairingUri.isNotEmpty()) {
            col.addView(makeSecondaryButton("Copiar URI de pareamento") {
                copyText("URI BLE", st.pairingUri)
            })
        }

        col.addView(TextView(this).apply {
            val active = st.stats.hasRoundSecrets
            text = if (active) {
                "Segredos voláteis em RAM ativos (escrutínio aberto)"
            } else {
                "Segredos em RAM zerados (ADR-0013)"
            }
            setTextColor(if (active) Color.parseColor("#E65100") else VERDE_IPB)
            textSize = 12f
            setPadding(0, dp(4), 0, dp(4))
        })

        st.resultado?.let { col.addView(buildResultadoCard(it)) }

        if (st.spikeTokens.isNotEmpty()) {
            val card = makeCard()
            card.addView(makeTitle("Tokens de teste (digite no outro celular)"))
            for (t in st.spikeTokens) {
                val row = LinearLayout(this).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                    setPadding(0, dp(4), 0, dp(4))
                }
                row.addView(TextView(this).apply {
                    text = "${t.token}  ${t.nome}"
                    typeface = Typeface.MONOSPACE
                    textSize = 14f
                    layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
                })
                row.addView(Button(this).apply {
                    text = "Copiar"
                    textSize = 11f
                    setOnClickListener { copyText("Token", t.token) }
                })
                card.addView(row)
            }
            col.addView(card)
        }

        // Fallback QR Code (ingerir V1:...)
        val qrCard = makeCard()
        qrCard.addView(makeTitle("Fallback QR Code (ingerir V1:...)"))
        val qrInput = EditText(this).apply {
            hint = "Cole a string V1:..."
            setText(savedQrIngest)
            textSize = 12f
        }
        qrCard.addView(qrInput)
        qrCard.addView(makePrimaryButton("Ingerir voto via QR") {
            savedQrIngest = qrInput.text.toString().trim()
            if (savedQrIngest.isNotEmpty()) {
                ble.boardIngestVoteQr(savedQrIngest)
                savedQrIngest = ""
            }
        })
        col.addView(qrCard)

        return col
    }

    // --- Visão Delegado / Relay ---

    private fun buildVoterView(st: StateSnapshot): LinearLayout {
        val col = makeColumn()
        if (ble.lastError.isNotEmpty()) col.addView(makeErrorText(ble.lastError))

        if (!st.paired) {
            val pending = st.pendingPairing
            if (pending != null) {
                val card = makeCard()
                card.addView(makeTitle("Mesa descoberta via BLE!"))
                card.addView(makeSubtext(pending.entidadeNome))
                card.addView(TextView(this).apply {
                    text = "SAS: ${pending.sas}"
                    textSize = 26f
                    typeface = Typeface.MONOSPACE
                    setTypeface(typeface, Typeface.BOLD)
                    setTextColor(VERDE_IPB)
                    setPadding(0, dp(6), 0, dp(6))
                })
                card.addView(makeSubtext("Confirme se o código de 4 dígitos bate com o da tela da Mesa."))
                card.addView(makePrimaryButton("Confirmar Mesa (SAS ${pending.sas})") {
                    ble.confirmPairing()
                })
                col.addView(card)
            } else {
                val card = makeCard()
                card.addView(makeTitle("Procurando Mesa ou Relay via BLE..."))
                card.addView(makeSubtext("Deixe o iPhone aberto na tela da Mesa ou Relay. Sem Wi-Fi nem internet."))
                if (!ble.isLocationEnabledForScan()) {
                    card.addView(makeWarningBanner("Ligue a Localização (GPS) no Android 11 para o scan BLE funcionar!"))
                }
                col.addView(card)
            }
            return col
        }

        st.anuncio?.let { an ->
            val card = makeCard()
            card.addView(makeTitle(an.entidadeNome))
            card.addView(makeSubtext("${an.cargoNome} · ${an.escrutinioNum}º escrutínio · ${an.statusLabel}"))
            card.addView(TextView(this).apply {
                text = "Progresso na Mesa: ${an.votaramCount} / ${an.presentesCount} votaram"
                setTextColor(VERDE_IPB)
                setTypeface(null, Typeface.BOLD)
                setPadding(0, dp(4), 0, 0)
            })
            col.addView(card)
        }

        st.voteTracker?.let { col.addView(buildVoteTrackerCard(it)) }
        st.resultado?.let { col.addView(buildResultadoCard(it)) }

        val ced = st.cedula
        if (ced != null && st.anuncio?.electionStatus == 1) {
            val card = makeCard()
            card.addView(makeTitle("Cédula recebida via GATT (${ced.votaveis.size} votáveis)"))

            val tokenEdit = EditText(this).apply {
                hint = "Token de 4 caracteres (ex.: K7M9)"
                setText(savedToken)
                typeface = Typeface.MONOSPACE
                inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_CAP_CHARACTERS
            }
            card.addView(tokenEdit)

            val rg = RadioGroup(this).apply { orientation = RadioGroup.HORIZONTAL }
            val rbCand = RadioButton(this).apply { id = 1; text = "Candidato" }
            val rbBranco = RadioButton(this).apply { id = 2; text = "Branco" }
            val rbNulo = RadioButton(this).apply { id = 3; text = "Nulo" }
            rg.addView(rbCand); rg.addView(rbBranco); rg.addView(rbNulo)
            rg.check(savedVoteKind)
            card.addView(rg)

            val labels = ced.votaveis.map { "${it.nome} (${it.unidade})" }
            val spinner = Spinner(this).apply {
                adapter = ArrayAdapter(this@MainActivity, android.R.layout.simple_spinner_dropdown_item, labels)
                if (savedVoteeIndex in labels.indices) setSelection(savedVoteeIndex)
                visibility = if (savedVoteKind == 1) View.VISIBLE else View.GONE
            }
            rg.setOnCheckedChangeListener { _, checkedId ->
                savedVoteKind = checkedId
                spinner.visibility = if (checkedId == 1) View.VISIBLE else View.GONE
            }
            card.addView(spinner)

            card.addView(makePrimaryButton("Enviar Voto Cifrado (87B E2EE)") {
                savedToken = tokenEdit.text.toString().trim().uppercase()
                savedVoteKind = rg.checkedRadioButtonId
                savedVoteeIndex = spinner.selectedItemPosition
                if (savedToken.length != 4) {
                    toast("Digite o token de 4 caracteres.")
                    return@makePrimaryButton
                }
                val voteeId = if (savedVoteKind == 1 && savedVoteeIndex in ced.votaveis.indices) {
                    ced.votaveis[savedVoteeIndex].electorId.toInt()
                } else {
                    0
                }
                ble.castVote(savedToken, savedVoteKind, voteeId)
            })
            col.addView(card)
        } else if (st.anuncio?.electionStatus == 1) {
            val card = makeCard()
            card.addView(makeTitle("Recebendo cédula fragmentada via GATT..."))
            col.addView(card)
        }

        return col
    }

    private fun buildVoteTrackerCard(tr: VoteTrackerSnapshot): LinearLayout {
        val card = makeCard()
        card.addView(makeTitle("Recibo do Voto: ${tr.statusText}"))
        val latTxt = if (tr.latencyMs >= 0) " · Latência: ${tr.latencyMs} ms" else ""
        card.addView(TextView(this).apply {
            text = "ID: ${tr.receiptId.take(8)} · Tentativas: ${tr.attempts}$latTxt"
            typeface = Typeface.MONOSPACE
            textSize = 13f
            setTextColor(
                when {
                    tr.pending -> Color.parseColor("#E65100")
                    tr.statusCode == 0 -> VERDE_IPB
                    else -> Color.RED
                }
            )
        })
        if (tr.qrVote.isNotEmpty()) {
            makeQrBitmap(tr.qrVote, 360)?.let { bmp ->
                card.addView(ImageView(this).apply {
                    setImageBitmap(bmp)
                    setPadding(0, dp(8), 0, dp(4))
                })
            }
            card.addView(makeSecondaryButton("Copiar Fallback QR (V1:...)") {
                copyText("QR Voto", tr.qrVote)
            })
        }
        return card
    }

    private fun buildResultadoCard(res: ResultadoSnapshot): LinearLayout {
        val card = makeCard()
        card.addView(makeTitle("Resultado Assinado · ${res.cargoNome} (${res.escrutinioNum}º escr.)"))
        card.addView(makeSubtext("Depositados: ${res.depositados} · Maioria: ${res.limiar} · Brancos: ${res.brancos} · Nulos: ${res.nulos}"))
        for (l in res.linhas) {
            val eleito = if (l.electorId == res.eleitoId) " [ELEITO]" else ""
            card.addView(TextView(this).apply {
                text = "${l.nome}$eleito — ${l.votos} voto(s)"
                textSize = 14f
                if (l.electorId == res.eleitoId) {
                    setTypeface(null, Typeface.BOLD)
                    setTextColor(VERDE_IPB)
                }
            })
        }
        return card
    }

    // --- Visão Malha & Logs ---

    private fun buildMeshLogsView(st: StateSnapshot): LinearLayout {
        val col = makeColumn()

        val tel = makeCard()
        tel.addView(makeTitle("Telemetria BLE"))
        tel.addView(TextView(this).apply {
            typeface = Typeface.MONOSPACE
            textSize = 12f
            text = "Pacotes RX: ${st.stats.packetsRx} · TX: ${st.stats.packetsTx} · Relay: ${st.stats.packetsRelayed}\n" +
                "Frames GATT RX: ${st.stats.framesRx} · TX: ${st.stats.framesTx} · Erros: ${st.stats.errors}"
        })
        col.addView(tel)

        val peersCard = makeCard()
        peersCard.addView(makeTitle("Pares GATT conectados (${st.peers.size})"))
        if (st.peers.isEmpty()) {
            peersCard.addView(makeSubtext("Nenhum par conectado ainda."))
        } else {
            for (p in st.peers) {
                peersCard.addView(TextView(this).apply {
                    typeface = Typeface.MONOSPACE
                    textSize = 12f
                    text = "${p.peerId.take(14)} · MTU ${p.mtu} · RX ${p.framesRx} · TX ${p.framesTx}"
                })
            }
        }
        col.addView(peersCard)

        val btnRow = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        btnRow.addView(makeSecondaryButton("Vetores v1") { ble.runVectorCheck() }.apply {
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        })
        btnRow.addView(makeSecondaryButton("Copiar logs") {
            copyText("Logs BLE", ble.allLogsText())
        }.apply {
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        })
        col.addView(btnRow)

        val logCard = makeCard()
        logCard.addView(TextView(this).apply {
            typeface = Typeface.MONOSPACE
            textSize = 11f
            text = ble.allLogsText().ifEmpty { "(sem logs ainda)" }
            setTextIsSelectable(true)
        })
        col.addView(logCard)

        return col
    }

    // --- Helpers de UI ---

    private fun wrapScroll(child: View): ScrollView = ScrollView(this).apply {
        layoutParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            0,
            1f,
        )
        addView(child)
    }

    private fun makeColumn(): LinearLayout = LinearLayout(this).apply {
        orientation = LinearLayout.VERTICAL
        setPadding(dp(16), dp(12), dp(16), dp(24))
    }

    private fun makeCard(): LinearLayout = LinearLayout(this).apply {
        orientation = LinearLayout.VERTICAL
        setPadding(dp(12), dp(12), dp(12), dp(12))
        background = GradientDrawable().apply {
            setColor(FUNDO_CARTAO)
            cornerRadius = dp(10).toFloat()
            setStroke(dp(1), BORDA)
        }
        layoutParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(6), 0, dp(6)) }
    }

    private fun makeTitle(txt: String): TextView = TextView(this).apply {
        text = txt
        textSize = 15f
        setTextColor(VERDE_ESCURO)
        setTypeface(null, Typeface.BOLD)
        setPadding(0, 0, 0, dp(4))
    }

    private fun makeSubtext(txt: String): TextView = TextView(this).apply {
        text = txt
        textSize = 13f
        setTextColor(Color.DKGRAY)
        setPadding(0, dp(2), 0, dp(4))
    }

    private fun makeWarningBanner(txt: String): TextView = TextView(this).apply {
        text = txt
        textSize = 13f
        setTextColor(Color.parseColor("#B71C1C"))
        setTypeface(null, Typeface.BOLD)
        setPadding(0, dp(4), 0, dp(6))
    }

    private fun makeErrorText(txt: String): TextView = TextView(this).apply {
        text = txt
        textSize = 13f
        setTextColor(Color.RED)
        setPadding(0, dp(4), 0, dp(6))
    }

    private fun makePrimaryButton(label: String, onClick: () -> Unit): Button = Button(this).apply {
        text = label
        setTextColor(Color.WHITE)
        setBackgroundColor(VERDE_IPB)
        layoutParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(6), 0, dp(6)) }
        setOnClickListener { onClick() }
    }

    private fun makeSecondaryButton(label: String, onClick: () -> Unit): Button = Button(this).apply {
        text = label
        setTextColor(VERDE_ESCURO)
        setBackgroundColor(FUNDO_CARTAO)
        layoutParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(4), 0, dp(4)) }
        setOnClickListener { onClick() }
    }

    private fun copyText(label: String, value: String) {
        val cm = getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        cm.setPrimaryClip(ClipData.newPlainText(label, value))
        toast("$label copiado!")
    }

    private fun toast(msg: String) {
        Toast.makeText(this, msg, Toast.LENGTH_SHORT).show()
    }

    private fun makeQrBitmap(content: String, size: Int): Bitmap? = try {
        val hints = mapOf(EncodeHintType.MARGIN to 1)
        val matrix = QRCodeWriter().encode(content, BarcodeFormat.QR_CODE, size, size, hints)
        val bmp = Bitmap.createBitmap(size, size, Bitmap.Config.RGB_565)
        for (x in 0 until size) {
            for (y in 0 until size) {
                bmp.setPixel(x, y, if (matrix[x, y]) Color.BLACK else Color.WHITE)
            }
        }
        bmp
    } catch (_: Exception) {
        null
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()
}
