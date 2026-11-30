package app.votacao.ipb

import android.Manifest
import android.app.AlertDialog
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.text.Editable
import android.text.InputFilter
import android.text.InputType
import android.text.TextWatcher
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import android.widget.ArrayAdapter
import android.widget.Button
import android.widget.CheckBox
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.Spinner
import android.widget.Switch
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AppCompatActivity
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions
import java.util.Calendar

/**
 * Aplicativo nativo Android do Votação IPB (v2 BLE Mesh).
 * Interface simples e amigável com identidade visual da IPB (ADR-0004) e
 * vocabulário do GTSI (GLOSSARY.md), sobre o motor Go único (SQLite + BLE E2EE).
 */
class MainActivity : AppCompatActivity() {
    companion object {
        private const val REQ_BLE_PERMS = 42
        private val VERDE_IPB = Color.parseColor("#0D5131")
        private val VERDE_SUAVE = Color.parseColor("#E8F3ED")
        private val FUNDO_PAGINA = Color.parseColor("#F4F7F5")
        private val BORDA = Color.parseColor("#D5DFDC")
        private val TEXTO_SEC = Color.parseColor("#5C6B64")
    }

    private lateinit var ble: BleMeshManager
    private lateinit var rootContainer: LinearLayout

    private var pendingAction: (() -> Unit)? = null
    private var showingManager = false
    private var showingTechDetails = false
    private var mesaTab = 0 // 0=Credenciamento/Chamada, 1=Votação, 2=Ata
    private var qrScanTarget = "" // "pairing" | "vote"

    // Jornada do Delegado / Sócio
    private var savedToken = ""
    private var tokenDraft = ""
    private var searchQuery = ""
    private var rolSearchQuery = ""
    private var selectedKind = 0 // 0=nada, 1=candidato, 2=branco, 3=nulo
    private var selectedVoteeId = 0L
    private var selectedLabel = ""
    private var selectedSubLabel = ""
    private var confirmingVote = false

    private var isTypingInput = false
    private var pendingDeferredRender = false

    // Solicitação de acesso (ADR-0017): Delegado sem Token
    private var showingSolicitar = false
    private var solForaDoRol = false
    private var solDismissed = false
    private var solRestoreTried = false
    private var solTokenShown = ""
    private var solRolQuery = ""
    private var solNomeDraft = ""
    private var solLocalDraft = ""
    private var solNascDraft = ""
    private var solNatoDraft = false

    private val qrLauncher = registerForActivityResult(ScanContract()) { result ->
        val code = result.contents?.trim()
        if (code.isNullOrEmpty()) return@registerForActivityResult
        when (qrScanTarget) {
            "pairing" -> {
                val lower = code.lowercase()
                if (lower.startsWith("http://") || lower.startsWith("https://")) {
                    openLanUrl(code)
                } else {
                    ensurePermissionsThen { ble.startVoter(code) }
                }
            }
            "vote" -> ble.boardIngestVoteQr(code)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O_MR1) {
            setShowWhenLocked(true)
            setTurnScreenOn(true)
        }
        ble = BleMeshManager(this) { onBleStateChanged() }

        rootContainer = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(FUNDO_PAGINA)
        }
        setContentView(rootContainer)
        ble.refreshElections()
        render()
        handleAutomationIntent(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleAutomationIntent(intent)
    }

    override fun onDestroy() {
        ble.stop()
        super.onDestroy()
    }

    private fun onBleStateChanged() {
        if (isTypingInput) {
            pendingDeferredRender = true
            return
        }
        render()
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
        val sol = intent.getBooleanExtra("auto_sol", false)
        ensurePermissionsThen {
            ble.startAutomated(
                mode = mode,
                expectedSas = sas,
                token = token,
                pairingUri = uri,
                dupTest = dup,
                closeAfter = closeAfter,
                sol = sol,
            )
        }
    }

    private fun launchQrScanner(target: String, prompt: String) {
        qrScanTarget = target
        val opts = ScanOptions().apply {
            setDesiredBarcodeFormats(ScanOptions.QR_CODE)
            setPrompt(prompt)
            setBeepEnabled(true)
            setOrientationLocked(true)
        }
        qrLauncher.launch(opts)
    }

    private fun requiredPermissions(): Array<String> =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            arrayOf(
                Manifest.permission.BLUETOOTH_SCAN,
                Manifest.permission.BLUETOOTH_CONNECT,
                Manifest.permission.BLUETOOTH_ADVERTISE,
            )
        } else {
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
                toast("Permita o acesso ao Bluetooth e à Localização para participar da votação.")
            }
            pendingAction = null
            render()
        }
    }

    private fun exitSession() {
        ble.stop()
        savedToken = ""
        tokenDraft = ""
        searchQuery = ""
        rolSearchQuery = ""
        resetSolicitarUi()
        solRestoreTried = false
        solTokenShown = ""
        selectedKind = 0
        selectedVoteeId = 0L
        selectedLabel = ""
        selectedSubLabel = ""
        confirmingVote = false
        showingTechDetails = false
        showingManager = false
        isTypingInput = false
        ble.refreshElections()
        render()
    }

    private fun confirmExitDialog() {
        AlertDialog.Builder(this)
            .setTitle("Sair da eleição?")
            .setMessage("Para entrar de novo e votar nos próximos escrutínios, você vai precisar digitar o seu token outra vez.")
            .setPositiveButton("Sim, sair") { _, _ -> exitSession() }
            .setNegativeButton("Continuar na eleição", null)
            .show()
    }

    // --- Renderização ---

    private fun render() {
        pendingDeferredRender = false
        val st = ble.state
        if (st.role == "idle") {
            window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        } else {
            window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        }

        if (st.role == "voter") syncSolicitacao(st)

        rootContainer.removeAllViews()
        when {
            showingTechDetails -> rootContainer.addView(wrapScroll(buildTechDetailsView(st)))
            st.role == "idle" && showingManager -> rootContainer.addView(wrapScroll(buildManagerView()))
            st.role == "idle" -> rootContainer.addView(wrapScroll(buildIdleView()))
            st.role == "board" -> {
                rootContainer.addView(buildBoardTopBar(st))
                rootContainer.addView(wrapScroll(buildBoardBody(st)))
            }
            else -> rootContainer.addView(wrapScroll(buildVoterView(st)))
        }
    }

    private fun addBrandHeader(col: LinearLayout, eyebrow: String?, title: String) {
        val logo = ImageView(this).apply {
            setImageResource(R.drawable.logo_ipb)
            adjustViewBounds = true
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT,
                dp(52),
            ).apply {
                gravity = Gravity.CENTER_HORIZONTAL
                setMargins(0, dp(18), 0, dp(10))
            }
        }
        col.addView(logo)

        if (!eyebrow.isNullOrBlank()) {
            col.addView(TextView(this).apply {
                text = eyebrow.uppercase()
                textSize = 11f
                setTextColor(TEXTO_SEC)
                setTypeface(null, Typeface.BOLD)
                gravity = Gravity.CENTER_HORIZONTAL
                setPadding(0, 0, 0, dp(2))
            })
        }

        col.addView(TextView(this).apply {
            text = title
            textSize = 24f
            setTextColor(VERDE_IPB)
            setTypeface(null, Typeface.BOLD)
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(0, 0, 0, dp(12))
        })
    }

    // --- Tela inicial ---

    private fun buildIdleView(): LinearLayout {
        val col = makeColumn()
        addBrandHeader(col, null, "Votação IPB")

        col.addView(TextView(this).apply {
            text = "Votação por escrutínio secreto,\nvia Bluetooth ou rede local."
            textSize = 15f
            setTextColor(TEXTO_SEC)
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(0, 0, 0, dp(16))
        })

        if (!ble.isBluetoothEnabled()) {
            col.addView(makeNoticeCard("Ligue o Bluetooth do celular para votar sem Wi-Fi."))
        }
        if (!ble.isLocationEnabledForScan()) {
            val aviso = makeNoticeCard("Ative a Localização do celular para encontrar a eleição por Bluetooth.")
            aviso.addView(makeSecondaryButton("Ativar Localização") {
                startActivity(Intent(Settings.ACTION_LOCATION_SOURCE_SETTINGS))
            })
            col.addView(aviso)
        }

        val salva = savedSolicitacao()
        if (salva != null) {
            val aviso = makeNoticeCard("Sua Solicitação de acesso (${salva.nome}) está aguardando a Mesa.")
            aviso.addView(makePrimaryButton("Continuar aguardando") {
                ensurePermissionsThen { ble.startVoter(salva.pairingUri) }
            })
            aviso.addView(makeSecondaryButton("Descartar pedido") {
                AlertDialog.Builder(this)
                    .setTitle("Descartar o pedido?")
                    .setMessage("Se a Mesa aprovar depois, o código não chegará a este aparelho e você terá de procurar a Mesa.")
                    .setPositiveButton("Descartar") { _, _ -> clearSavedSolicitacao(); render() }
                    .setNegativeButton("Manter", null)
                    .show()
            })
            col.addView(aviso)
        }

        val card = makeCard()
        card.addView(makePrimaryButton("Entrar para votar") {
            ensurePermissionsThen { ble.startVoter("") }
        })
        card.addView(makeSecondaryButton("Ler QR Code da eleição") {
            launchQrScanner("pairing", "Aponte para o QR Code na tela da Mesa (Bluetooth ou Wi-Fi)")
        })
        card.addView(TextView(this).apply {
            text = "Entrar por endereço da rede local (Wi-Fi)"
            textSize = 14f
            setTextColor(VERDE_IPB)
            setTypeface(null, Typeface.BOLD)
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(8), dp(12), dp(8), dp(4))
            setOnClickListener { showLanAddressDialog() }
        })
        col.addView(card)

        val mesaCard = makeCard()
        mesaCard.addView(TextView(this).apply {
            text = "Para a Mesa"
            textSize = 13f
            setTextColor(TEXTO_SEC)
            setTypeface(null, Typeface.BOLD)
            setPadding(0, 0, 0, dp(4))
        })
        mesaCard.addView(makeSecondaryButton("Gerenciar ou abrir eleição") {
            ble.refreshElections()
            showingManager = true
            render()
        })
        col.addView(mesaCard)

        if (ble.lastError.isNotEmpty()) {
            col.addView(makeErrorText(ble.lastError))
        }

        col.addView(makeFooterLink("Detalhes técnicos") {
            showingTechDetails = true
            render()
        })
        return col
    }

    // --- Gerenciador de Eleições (Mesa) ---

    private fun buildManagerView(): LinearLayout {
        val col = makeColumn()
        col.addView(makeSecondaryButton("← Voltar") {
            showingManager = false
            render()
        })
        addBrandHeader(col, null, "Eleições")

        col.addView(makePrimaryButton("+ Nova eleição") {
            showCreateElectionDialog()
        })

        if (ble.elections.isEmpty()) {
            val empty = makeCard()
            empty.addView(centeredText("Nenhuma eleição criada ainda.", 15f, Color.BLACK, bold = true))
            empty.addView(centeredText("Toque em \"+ Nova eleição\" para configurar uma Plenária ou Congresso real, ou use a eleição de exemplo abaixo.", 13f, TEXTO_SEC, bold = false))
            col.addView(empty)
        } else {
            for (item in ble.elections) {
                val card = makeCard()
                card.addView(makeCardTitle(item.nome))
                val status = when {
                    item.encerrada -> "Encerrada"
                    item.aberta -> "Aberta"
                    else -> "Em preparação"
                }
                card.addView(makeSubtext("${item.sociedade} · ${ambitoLabel(item.ambito)} · ${item.ano} · ${item.votantes} no rol · $status"))
                val btnRow = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
                btnRow.addView(makePrimaryButton("Abrir") {
                    mesaTab = if (item.aberta) 1 else 0
                    ensurePermissionsThen { ble.openElection(item.file) }
                }.apply {
                    layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                        setMargins(0, dp(4), dp(6), 0)
                    }
                })
                btnRow.addView(makeSecondaryButton("Excluir") {
                    AlertDialog.Builder(this)
                        .setTitle("Excluir ${item.nome}?")
                        .setMessage("Esta ação remove a eleição e todo o seu histórico do aparelho.")
                        .setPositiveButton("Excluir") { _, _ -> ble.deleteElection(item.file) }
                        .setNegativeButton("Cancelar", null)
                        .show()
                }.apply {
                    layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                        setMargins(dp(6), dp(4), 0, 0)
                    }
                })
                card.addView(btnRow)
                col.addView(card)
            }
        }

        col.addView(makeFooterLink("Simular eleição de exemplo (teste rápido)") {
            mesaTab = 1
            ensurePermissionsThen { ble.startBoard() }
        })
        return col
    }

    private fun showCreateElectionDialog() {
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(12), dp(20), dp(4))
        }
        val nomeInput = EditText(this).apply { hint = "Nome da entidade (ex.: Federação de UMPs)" }
        box.addView(nomeInput)

        val sociedades = listOf("UMP", "UPA", "UPH", "SAF", "UCP")
        val socSpinner = Spinner(this).apply {
            adapter = ArrayAdapter(this@MainActivity, android.R.layout.simple_spinner_dropdown_item, sociedades)
        }
        box.addView(makeSubtext("Sociedade Interna"))
        box.addView(socSpinner)

        val ambitosKeys = listOf("local", "federacao", "sinodal", "nacional")
        val ambitosLabels = listOf("Local (Plenária)", "Federação", "Confederação Sinodal", "Confederação Nacional")
        val ambSpinner = Spinner(this).apply {
            adapter = ArrayAdapter(this@MainActivity, android.R.layout.simple_spinner_dropdown_item, ambitosLabels)
            setSelection(1)
        }
        box.addView(makeSubtext("Âmbito"))
        box.addView(ambSpinner)

        val anoAtual = Calendar.getInstance().get(Calendar.YEAR)
        val anoInput = EditText(this).apply {
            hint = "Ano"
            setText(anoAtual.toString())
            inputType = InputType.TYPE_CLASS_NUMBER
        }
        box.addView(anoInput)

        AlertDialog.Builder(this)
            .setTitle("Nova eleição")
            .setView(box)
            .setPositiveButton("Criar") { _, _ ->
                val nome = nomeInput.text.toString().trim()
                val soc = sociedades[socSpinner.selectedItemPosition]
                val amb = ambitosKeys[ambSpinner.selectedItemPosition]
                val ano = anoInput.text.toString().toIntOrNull() ?: anoAtual
                if (nome.isEmpty()) {
                    toast("Informe o nome da entidade.")
                    return@setPositiveButton
                }
                mesaTab = 0
                ensurePermissionsThen { ble.createElection(amb, soc, nome, ano) }
            }
            .setNegativeButton("Cancelar", null)
            .show()
    }

    // --- Painel da Mesa (3 abas) ---

    private fun buildBoardTopBar(st: StateSnapshot): View {
        val board = st.board
        val bar = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(VERDE_IPB)
            setPadding(dp(16), dp(34), dp(16), dp(10))
        }
        val row = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        val left = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        }
        left.addView(TextView(this).apply {
            text = board?.congress?.nome ?: st.anuncio?.entidadeNome ?: "Mesa da Eleição"
            setTextColor(Color.WHITE)
            textSize = 17f
            setTypeface(null, Typeface.BOLD)
        })
        if (st.sas.isNotEmpty()) {
            val lanAtiva = st.lan?.running == true
            left.addView(TextView(this).apply {
                text = "Código: ${st.sas} · ${if (lanAtiva) "Bluetooth + Wi-Fi" else "Bluetooth"}"
                setTextColor(Color.parseColor("#D8F3EA"))
                typeface = Typeface.MONOSPACE
                setTypeface(typeface, Typeface.BOLD)
                textSize = 13f
            })
        }
        row.addView(left)

        row.addView(TextView(this).apply {
            text = "QR / Wi-Fi"
            setTextColor(Color.WHITE)
            setTypeface(null, Typeface.BOLD)
            setPadding(dp(10), dp(6), dp(10), dp(6))
            background = roundedBox(Color.parseColor("#1D6E48"), Color.TRANSPARENT, radiusDp = 8)
            setOnClickListener { showBoardQrDialog() }
        })
        row.addView(TextView(this).apply {
            text = "Sair"
            setTextColor(Color.WHITE)
            setTypeface(null, Typeface.BOLD)
            setPadding(dp(14), dp(6), dp(4), dp(6))
            setOnClickListener { exitSession() }
        })
        bar.addView(row)

        val tabs = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, dp(10), 0, 0)
        }
        val credLabel = board?.termos?.credenciamento ?: "Credenciamento"
        tabs.addView(makeBoardTab(credLabel, mesaTab == 0) { mesaTab = 0; render() })
        tabs.addView(makeBoardTab("Votação", mesaTab == 1) { mesaTab = 1; render() })
        tabs.addView(makeBoardTab("Ata", mesaTab == 2) { mesaTab = 2; render() })
        bar.addView(tabs)
        return bar
    }

    private fun makeBoardTab(label: String, selected: Boolean, onClick: () -> Unit): TextView = TextView(this).apply {
        text = label
        gravity = Gravity.CENTER
        textSize = 13f
        setTypeface(null, Typeface.BOLD)
        setTextColor(if (selected) VERDE_IPB else Color.WHITE)
        setPadding(dp(8), dp(8), dp(8), dp(8))
        background = roundedBox(
            if (selected) Color.WHITE else Color.parseColor("#196340"),
            Color.TRANSPARENT,
            radiusDp = 8,
        )
        layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
            setMargins(dp(3), 0, dp(3), 0)
        }
        setOnClickListener { onClick() }
    }

    private fun buildBoardBody(st: StateSnapshot): LinearLayout {
        val col = makeColumn()
        if (ble.lastError.isNotEmpty()) col.addView(makeErrorText(ble.lastError))

        when (mesaTab) {
            0 -> addBoardCredenciamento(col, st)
            1 -> addBoardVotacao(col, st)
            else -> addBoardAta(col, st.board)
        }

        col.addView(makeFooterLink("Detalhes técnicos") {
            showingTechDetails = true
            render()
        })
        return col
    }

    private fun addBoardCredenciamento(col: LinearLayout, st: StateSnapshot) {
        val board = st.board ?: return
        val q = board.quorum
        val termos = board.termos
        val lan = st.lan

        // Cartão de Conexão (Bluetooth + Rede local Wi-Fi / Telão)
        val connCard = makeCard()
        val connTop = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        connTop.addView(makeCardTitle("Conexão dos votantes").apply {
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        })
        connTop.addView(TextView(this).apply {
            text = "QR e Wi-Fi"
            textSize = 13f
            setTextColor(VERDE_IPB)
            setTypeface(null, Typeface.BOLD)
            setPadding(dp(10), dp(5), dp(10), dp(5))
            background = roundedBox(VERDE_SUAVE, VERDE_IPB, radiusDp = 8)
            setOnClickListener { showBoardQrDialog() }
        })
        connCard.addView(connTop)

        val pills = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            setPadding(0, dp(6), 0, dp(4))
        }
        pills.addView(makePill("● Bluetooth ativo", VERDE_SUAVE, VERDE_IPB))
        val sp = View(this).apply { layoutParams = LinearLayout.LayoutParams(dp(8), 1) }
        pills.addView(sp)
        val lanRunning = lan?.running == true
        pills.addView(
            makePill(
                if (lanRunning) "● Wi-Fi ativo" else "Wi-Fi desligado",
                if (lanRunning) VERDE_SUAVE else Color.parseColor("#EEF2F0"),
                if (lanRunning) VERDE_IPB else TEXTO_SEC,
            )
        )
        connCard.addView(pills)
        if (lan != null && lan.running) {
            connCard.addView(TextView(this).apply {
                text = "Rede local: ${lan.url}  ·  Telão: /screen"
                typeface = Typeface.MONOSPACE
                textSize = 12f
                setTextColor(TEXTO_SEC)
                setPadding(0, dp(2), 0, 0)
            })
        }
        col.addView(connCard)

        val qCard = makeCard()
        val topRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        topRow.addView(makeCardTitle("Quórum").apply {
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        })
        topRow.addView(
            makePill(
                if (q.ok) "● Atingido" else "● Aguardando",
                if (q.ok) VERDE_SUAVE else Color.parseColor("#FEF3C7"),
                if (q.ok) VERDE_IPB else Color.parseColor("#92400E"),
            )
        )
        qCard.addView(topRow)
        qCard.addView(makeSubtext("Presentes: ${q.presentes} de ${q.rolTotal} no rol · Elegíveis: ${q.elegiveis} (mín. ${q.cargosAtivos} cargos)"))
        if (termos.usaUnidades) {
            qCard.addView(makeSubtext("${termos.unidade}s representadas: ${q.unidadesRepr} de ${q.unidadesTotal}"))
        }
        if (!board.congress.aberturaDeclarada) {
            val abBtn = makePrimaryButton("Declarar abertura") { ble.boardDeclararAbertura() }.apply {
                isEnabled = q.ok && q.elegiveisOk
                alpha = if (isEnabled) 1f else 0.45f
            }
            qCard.addView(abBtn)
        } else {
            qCard.addView(TextView(this).apply {
                text = "Abertura declarada ✓ — abra os escrutínios na aba Votação."
                textSize = 13f
                setTextColor(VERDE_IPB)
                setTypeface(null, Typeface.BOLD)
            })
        }
        col.addView(qCard)

        col.addView(buildSolicitacoesFilaCard(board))

        val actRow = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
        actRow.addView(makePrimaryButton("+ ${termos.votante}") {
            showAddElectorDialog(termos)
        }.apply {
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                setMargins(0, dp(4), dp(6), dp(4))
            }
        })
        actRow.addView(makeSecondaryButton("Reemitir token") {
            val tok = ble.boardReemitirToken()
            if (tok.isNotEmpty()) showIssuedTokenDialog("Token reemitido", tok)
        }.apply {
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                setMargins(dp(6), dp(4), 0, dp(4))
            }
        })
        col.addView(actRow)

        val rolCard = makeCard()
        val listBox = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }

        fun rebuildRol(query: String) {
            listBox.removeAllViews()
            val qStr = query.trim().lowercase()
            val items = board.electors.filter {
                qStr.isEmpty() || it.nome.lowercase().contains(qStr) || it.localNome.lowercase().contains(qStr)
            }
            if (items.isEmpty()) {
                listBox.addView(makeSubtext("Nenhuma pessoa cadastrada ainda."))
                return
            }
            for (e in items) {
                val row = LinearLayout(this).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                    setPadding(0, dp(8), 0, dp(8))
                }
                val info = LinearLayout(this).apply {
                    orientation = LinearLayout.VERTICAL
                    layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
                }
                info.addView(TextView(this).apply {
                    text = e.nome
                    textSize = 15f
                    setTextColor(Color.BLACK)
                    setTypeface(null, Typeface.BOLD)
                })
                val sub = listOfNotNull(
                    e.localNome.takeIf { it.isNotEmpty() },
                    if (e.nato) "Nato" else null,
                    e.credenciadoPorSolicitacaoEm.takeIf { it.isNotEmpty() }?.let { "por Solicitação às $it" },
                ).joinToString(" · ")
                if (sub.isNotEmpty()) {
                    info.addView(TextView(this).apply {
                        text = sub
                        textSize = 12f
                        setTextColor(TEXTO_SEC)
                    })
                }
                row.addView(info)

                if (!e.credenciado) {
                    row.addView(Button(this).apply {
                        text = if (termos.usaUnidades) "Credenciar" else "Presente"
                        isAllCaps = false
                        setTextColor(Color.WHITE)
                        background = roundedBox(VERDE_IPB, Color.TRANSPARENT, radiusDp = 8)
                        setPadding(dp(12), dp(6), dp(12), dp(6))
                        setOnClickListener {
                            isTypingInput = false
                            val res = ble.boardCredenciar(e.id)
                            val conf = res.conflito
                            if (conf != null) {
                                showConflitoDialog(conf)
                            } else if (res.ok && res.issuedToken.isNotEmpty()) {
                                showIssuedTokenDialog(e.nome, res.issuedToken)
                            }
                        }
                    })
                } else {
                    if (e.credenciadoPorSolicitacaoEm.isNotEmpty()) {
                        // Conflito (ADR-0017): se a pessoa real chegar, a Mesa reemite o Token.
                        row.addView(Button(this).apply {
                            text = "Chegou?"
                            isAllCaps = false
                            setTextColor(Color.parseColor("#92400E"))
                            background = roundedBox(Color.parseColor("#FEF3C7"), Color.TRANSPARENT, radiusDp = 8)
                            setPadding(dp(10), dp(6), dp(10), dp(6))
                            layoutParams = LinearLayout.LayoutParams(
                                LinearLayout.LayoutParams.WRAP_CONTENT,
                                LinearLayout.LayoutParams.WRAP_CONTENT,
                            ).apply { setMargins(0, 0, dp(6), 0) }
                            setOnClickListener {
                                isTypingInput = false
                                val res = ble.boardCredenciar(e.id)
                                res.conflito?.let { showConflitoDialog(it) }
                            }
                        })
                    }
                    row.addView(Button(this).apply {
                        text = if (e.presente) "Presente ✓" else "Ausente"
                        isAllCaps = false
                        setTextColor(VERDE_IPB)
                        background = roundedBox(VERDE_SUAVE, Color.TRANSPARENT, radiusDp = 8)
                        setPadding(dp(12), dp(6), dp(12), dp(6))
                        setOnClickListener {
                            isTypingInput = false
                            ble.boardSetPresente(e.id, !e.presente)
                        }
                    })
                }
                listBox.addView(row)
            }
        }

        val searchBox = EditText(this).apply {
            hint = "Buscar no rol…"
            setText(rolSearchQuery)
            setPadding(dp(12), dp(10), dp(12), dp(10))
            background = roundedBox(FUNDO_PAGINA, Color.TRANSPARENT)
            setOnFocusChangeListener { _, hasFocus ->
                isTypingInput = hasFocus
                if (!hasFocus && pendingDeferredRender) render()
            }
            addTextChangedListener(object : TextWatcher {
                override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
                override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
                override fun afterTextChanged(s: Editable?) {
                    rolSearchQuery = s?.toString() ?: ""
                    rebuildRol(rolSearchQuery)
                }
            })
        }
        rolCard.addView(searchBox)
        rolCard.addView(listBox)
        rebuildRol(rolSearchQuery)
        col.addView(rolCard)
    }

    private fun showAddElectorDialog(termos: TerminologiaSnapshot) {
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(12), dp(20), dp(4))
        }
        val nomeEdit = EditText(this).apply { hint = "Nome completo" }
        box.addView(nomeEdit)
        var localEdit: EditText? = null
        var natoCheck: CheckBox? = null
        if (termos.usaUnidades) {
            localEdit = EditText(this).apply { hint = termos.unidade }
            natoCheck = CheckBox(this).apply { text = "Delegado nato" }
            box.addView(localEdit)
            box.addView(natoCheck)
        }
        val nascEdit = EditText(this).apply { hint = "Nascimento (AAAA-MM-DD, opcional)" }
        box.addView(nascEdit)

        AlertDialog.Builder(this)
            .setTitle("Cadastrar ${termos.votante}")
            .setView(box)
            .setPositiveButton("Salvar") { _, _ ->
                val nome = nomeEdit.text.toString().trim()
                if (nome.isEmpty()) {
                    toast("Informe o nome.")
                    return@setPositiveButton
                }
                ble.boardAddElector(
                    nome = nome,
                    localNome = localEdit?.text?.toString()?.trim() ?: "",
                    nato = natoCheck?.isChecked == true,
                    nascimento = nascEdit.text.toString().trim(),
                )
            }
            .setNegativeButton("Cancelar", null)
            .show()
    }

    private fun showIssuedTokenDialog(nome: String, token: String) {
        AlertDialog.Builder(this)
            .setTitle(nome)
            .setMessage("Entregue este código de 4 caracteres ao votante:\n\n$token")
            .setPositiveButton("Copiar") { _, _ -> copyText("Token", token) }
            .setNegativeButton("OK", null)
            .show()
    }

    private fun openLanUrl(raw: String) {
        var text = raw.trim()
        if (text.isEmpty()) return
        if (!text.lowercase().startsWith("http://") && !text.lowercase().startsWith("https://")) {
            text = "http://$text"
        }
        try {
            startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(text)))
        } catch (_: Exception) {
            toast("Não foi possível abrir o endereço: $text")
        }
    }

    private fun showLanAddressDialog() {
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(12), dp(20), dp(4))
        }
        val input = EditText(this).apply {
            hint = "Ex.: 192.168.1.10:8090"
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
        }
        box.addView(makeSubtext("Digite o endereço exibido pela Mesa na mesma rede Wi-Fi."))
        box.addView(input)

        AlertDialog.Builder(this)
            .setTitle("Entrar pela rede local (Wi-Fi)")
            .setView(box)
            .setPositiveButton("Abrir") { _, _ -> openLanUrl(input.text.toString()) }
            .setNegativeButton("Cancelar", null)
            .show()
    }

    private fun showBoardQrDialog() {
        val container = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(18), dp(14), dp(18), dp(10))
        }

        fun rebuildDialogContent() {
            container.removeAllViews()
            val cur = ble.state

            // 1) Bluetooth (sem internet)
            container.addView(TextView(this).apply {
                text = "Bluetooth (sem internet) — Ativo"
                textSize = 15f
                setTextColor(VERDE_IPB)
                setTypeface(null, Typeface.BOLD)
            })
            if (cur.pairingUri.isNotEmpty()) {
                makeQrBitmap(cur.pairingUri, 440)?.let { bmp ->
                    container.addView(ImageView(this).apply {
                        setImageBitmap(bmp)
                        layoutParams = LinearLayout.LayoutParams(
                            LinearLayout.LayoutParams.WRAP_CONTENT,
                            LinearLayout.LayoutParams.WRAP_CONTENT,
                        ).apply {
                            gravity = Gravity.CENTER_HORIZONTAL
                            setMargins(0, dp(8), 0, dp(4))
                        }
                    })
                }
            }
            if (cur.sas.isNotEmpty()) {
                val badge = makeCodeBadge(cur.sas)
                (badge.layoutParams as? LinearLayout.LayoutParams)?.gravity = Gravity.CENTER_HORIZONTAL
                container.addView(badge)
            }
            container.addView(
                centeredText(
                    "Para quem usa o app Votação IPB: leia este QR Code ou toque em \"Entrar para votar\" e confira o código acima.",
                    12f,
                    TEXTO_SEC,
                    bold = false,
                )
            )

            // Divisória
            container.addView(View(this).apply {
                setBackgroundColor(BORDA)
                layoutParams = LinearLayout.LayoutParams(
                    LinearLayout.LayoutParams.MATCH_PARENT,
                    dp(1),
                ).apply { setMargins(0, dp(14), 0, dp(14)) }
            })

            // 2) Rede local (Wi-Fi / Navegador / Telão)
            val lan = cur.lan
            val lanRunning = lan?.running == true
            val sw = Switch(this).apply {
                text = "Rede local (Wi-Fi / Navegador / Telão)"
                textSize = 15f
                setTextColor(VERDE_IPB)
                setTypeface(null, Typeface.BOLD)
                isChecked = lanRunning
                setOnCheckedChangeListener { _, isChecked ->
                    if (isChecked) ble.startLan() else ble.stopLan()
                    rebuildDialogContent()
                }
            }
            container.addView(sw)

            if (lan != null && lan.running) {
                makeQrBitmap(lan.url, 400)?.let { bmp ->
                    container.addView(ImageView(this).apply {
                        setImageBitmap(bmp)
                        layoutParams = LinearLayout.LayoutParams(
                            LinearLayout.LayoutParams.WRAP_CONTENT,
                            LinearLayout.LayoutParams.WRAP_CONTENT,
                        ).apply {
                            gravity = Gravity.CENTER_HORIZONTAL
                            setMargins(0, dp(10), 0, dp(4))
                        }
                    })
                }
                container.addView(centeredText("QR Code para votar pelo navegador (Wi-Fi)", 12f, TEXTO_SEC, bold = false))

                container.addView(makeSubtext("Votação pelo navegador:"))
                container.addView(TextView(this).apply {
                    text = lan.url
                    typeface = Typeface.MONOSPACE
                    setTypeface(typeface, Typeface.BOLD)
                    textSize = 14f
                    setTextColor(Color.BLACK)
                })
                container.addView(makeSecondaryButton("Copiar endereço da votação") {
                    copyText("Endereço da votação", lan.url)
                })

                container.addView(makeSubtext("Telão de projeção:"))
                container.addView(TextView(this).apply {
                    text = lan.screenUrl
                    typeface = Typeface.MONOSPACE
                    setTypeface(typeface, Typeface.BOLD)
                    textSize = 14f
                    setTextColor(Color.BLACK)
                })
                val telaoBtns = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
                telaoBtns.addView(makeSecondaryButton("Copiar Telão") {
                    copyText("Endereço do Telão", lan.screenUrl)
                }.apply {
                    layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                        setMargins(0, dp(4), dp(4), dp(4))
                    }
                })
                telaoBtns.addView(makePrimaryButton("Abrir Telão") {
                    openLanUrl(lan.screenUrl)
                }.apply {
                    layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                        setMargins(dp(4), dp(4), 0, dp(4))
                    }
                })
                container.addView(telaoBtns)

                container.addView(makeSubtext("PIN da Mesa no navegador (/board): ${lan.pin}"))
                container.addView(makeSecondaryButton("Copiar PIN da Mesa (${lan.pin})") {
                    copyText("PIN da Mesa", lan.pin)
                })
            } else {
                container.addView(
                    makeSubtext("Ligue quando houver Wi-Fi ou ponto de acesso no local e quiser liberar votação pelo navegador ou projetar o Telão.")
                )
            }
        }

        rebuildDialogContent()
        val scroll = ScrollView(this).apply { addView(container) }
        AlertDialog.Builder(this)
            .setTitle("Acesso à Eleição")
            .setView(scroll)
            .setPositiveButton("Fechar", null)
            .show()
    }

    private fun addBoardVotacao(col: LinearLayout, st: StateSnapshot) {
        val an = st.anuncio
        if (an != null && an.electionStatus == 1) {
            val card = makeCard()
            val headerRow = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
            }
            val left = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            }
            left.addView(TextView(this).apply {
                text = "ESCRUTÍNIO ${an.escrutinioNum}"
                textSize = 11f
                setTextColor(TEXTO_SEC)
                setTypeface(null, Typeface.BOLD)
            })
            left.addView(TextView(this).apply {
                text = an.cargoNome
                textSize = 22f
                setTextColor(VERDE_IPB)
                setTypeface(null, Typeface.BOLD)
            })
            headerRow.addView(left)
            headerRow.addView(makePill("● Aberta", VERDE_SUAVE, VERDE_IPB))
            card.addView(headerRow)

            card.addView(TextView(this).apply {
                text = "${an.votaramCount} de ${an.presentesCount} votaram"
                textSize = 20f
                setTextColor(Color.BLACK)
                setTypeface(null, Typeface.BOLD)
                setPadding(0, dp(10), 0, dp(4))
            })
            card.addView(makeSubtext("Por sigilo do escrutínio, o placar só aparece após encerrar."))
            card.addView(makePrimaryButton("Encerrar votação e apurar") { ble.boardCloseRound() })
            card.addView(makeSecondaryButton("Ler QR de voto (contingência)") {
                launchQrScanner("vote", "Aponte para o QR Code do voto no celular do delegado")
            })
            col.addView(card)
        }

        st.resultado?.let { col.addView(buildResultadoCard(it)) }

        st.board?.let { board ->
            val posCard = makeCard()
            posCard.addView(makeCardTitle("Cargos da Diretoria"))
            if (!board.congress.aberturaDeclarada) {
                posCard.addView(makeSubtext("Declare a abertura na aba ${board.termos.credenciamento} antes de abrir os escrutínios."))
            }
            for (pos in board.positions) {
                val row = LinearLayout(this).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                    setPadding(0, dp(8), 0, dp(8))
                }
                val left = LinearLayout(this).apply {
                    orientation = LinearLayout.VERTICAL
                    layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
                }
                left.addView(TextView(this).apply {
                    text = pos.nome
                    textSize = 15f
                    setTextColor(Color.BLACK)
                    setTypeface(null, Typeface.BOLD)
                })
                val stTxt = when {
                    pos.eleitoNome.isNotEmpty() -> "Eleito: ${pos.eleitoNome}"
                    pos.status == "em_eleicao" -> "Em votação agora"
                    pos.ultimoEscrutinio > 0 -> "${pos.ultimoEscrutinio}º escrutínio sem eleito"
                    else -> "Pendente"
                }
                left.addView(TextView(this).apply {
                    text = stTxt
                    textSize = 12f
                    setTextColor(if (pos.eleitoNome.isNotEmpty()) VERDE_IPB else TEXTO_SEC)
                })
                row.addView(left)

                if (pos.podeAbrir || pos.podeProximoTurno) {
                    val label = if (pos.podeAbrir) "Abrir 1º escr." else "Abrir ${pos.ultimoEscrutinio + 1}º escr."
                    row.addView(Button(this).apply {
                        text = label
                        isAllCaps = false
                        setTextColor(Color.WHITE)
                        background = roundedBox(VERDE_IPB, Color.TRANSPARENT, radiusDp = 8)
                        setPadding(dp(12), dp(6), dp(12), dp(6))
                        setOnClickListener { ble.boardOpenPosition(pos.id) }
                    })
                }
                posCard.addView(row)
            }
            col.addView(posCard)

            if (board.canUndo) {
                col.addView(makeSecondaryButton("Desfazer: ${board.lastOpDesc}") {
                    ble.boardUndoLast()
                })
            }
        }

        if (st.spikeTokens.isNotEmpty()) {
            val card = makeCard()
            card.addView(makeCardTitle("Tokens de teste (modo exemplo)"))
            for (t in st.spikeTokens) {
                val row = LinearLayout(this).apply {
                    orientation = LinearLayout.HORIZONTAL
                    gravity = Gravity.CENTER_VERTICAL
                    setPadding(0, dp(4), 0, dp(4))
                }
                row.addView(TextView(this).apply {
                    text = t.token
                    typeface = Typeface.MONOSPACE
                    setTypeface(typeface, Typeface.BOLD)
                    textSize = 15f
                    setTextColor(VERDE_IPB)
                    setPadding(dp(8), dp(4), dp(8), dp(4))
                    background = roundedBox(VERDE_SUAVE, Color.TRANSPARENT)
                })
                row.addView(TextView(this).apply {
                    text = "  ${t.nome}"
                    textSize = 14f
                    setTextColor(Color.BLACK)
                    layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
                })
                row.addView(TextView(this).apply {
                    text = "Copiar"
                    textSize = 13f
                    setTextColor(VERDE_IPB)
                    setTypeface(null, Typeface.BOLD)
                    setOnClickListener { copyText("Token", t.token) }
                })
                card.addView(row)
            }
            col.addView(card)
        }
    }

    private fun addBoardAta(col: LinearLayout, board: BoardManagementSnapshot?) {
        if (board == null) return
        val card = makeCard()
        card.addView(makeCardTitle("Diretoria Eleita"))
        for (pos in board.positions) {
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                setPadding(0, dp(6), 0, dp(6))
            }
            row.addView(TextView(this).apply {
                text = pos.nome
                textSize = 15f
                setTextColor(Color.BLACK)
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            })
            row.addView(TextView(this).apply {
                text = pos.eleitoNome.ifEmpty { "—" }
                textSize = 15f
                setTextColor(if (pos.eleitoNome.isNotEmpty()) VERDE_IPB else TEXTO_SEC)
                if (pos.eleitoNome.isNotEmpty()) setTypeface(null, Typeface.BOLD)
            })
            card.addView(row)
        }

        val rs = board.resumoSolicitacoes
        if (rs.credenciados + rs.recusadas + rs.pendentes > 0) {
            card.addView(makeSubtext("Solicitações de acesso: ${rs.credenciados} credenciados · ${rs.recusadas} recusadas · ${rs.pendentes} pendentes"))
        }
        card.addView(makePrimaryButton("Compartilhar Ata / Relatório") {
            val txt = ble.boardGenerateReport()
            if (txt.isEmpty()) {
                toast("Não foi possível gerar o relatório.")
                return@makePrimaryButton
            }
            val sendIntent = Intent(Intent.ACTION_SEND).apply {
                type = "text/plain"
                putExtra(Intent.EXTRA_SUBJECT, "Ata de Apuração — ${board.congress.nome}")
                putExtra(Intent.EXTRA_TEXT, txt)
            }
            startActivity(Intent.createChooser(sendIntent, "Compartilhar Ata"))
        })

        card.addView(makeSecondaryButton(if (board.congress.encerrada) "Reabrir eleição" else "Encerrar eleição") {
            ble.boardSetEleicaoEncerrada(!board.congress.encerrada)
        })
        col.addView(card)
    }

    // --- Fluxo do Delegado / Sócio ---

    private fun buildVoterView(st: StateSnapshot): LinearLayout {
        val col = makeColumn()
        val entidade = st.anuncio?.entidadeNome
        addBrandHeader(col, entidade, if (entidade != null) "Área de Votação" else "Entrar na eleição")

        if (!st.paired) {
            val pending = st.pendingPairing
            val card = makeCard()
            if (pending != null) {
                card.addView(centeredText(pending.entidadeNome, 18f, Color.BLACK, bold = true))
                card.addView(centeredText("Confira com a Mesa o código da eleição:", 14f, TEXTO_SEC, bold = false))
                card.addView(makeCodeBadge(pending.sas))
                card.addView(makePrimaryButton("Entrar na eleição") { ble.confirmPairing() })
            } else {
                card.addView(centeredText("Procurando a eleição por perto…", 17f, VERDE_IPB, bold = true))
                card.addView(centeredText("Mantenha o Bluetooth ligado e aguarde alguns segundos.", 14f, TEXTO_SEC, bold = false))
                if (!ble.isLocationEnabledForScan()) {
                    card.addView(makeSecondaryButton("Ativar Localização") {
                        startActivity(Intent(Settings.ACTION_LOCATION_SOURCE_SETTINGS))
                    })
                }
            }
            col.addView(card)
        } else if (savedToken.isEmpty()) {
            val sol = st.solicitacao
            when {
                sol != null && !solDismissed -> col.addView(buildSolicitacaoStatusCard(st, sol))
                showingSolicitar && solForaDoRol -> col.addView(buildForaDoRolCard(st))
                showingSolicitar -> col.addView(buildRolSearchCard(st))
                else -> col.addView(buildTokenEntryCard(st))
            }
        } else {
            val tv = st.tokenValidation
            if (tv != null && tv.resolved && !tv.valid) {
                val warn = makeNoticeCard(tv.message)
                warn.addView(makeSecondaryButton("Trocar token") {
                    savedToken = ""
                    tokenDraft = ""
                    render()
                })
                col.addView(warn)
            }

            val an = st.anuncio
            val ced = st.cedula
            val tr = st.voteTracker
            val votouNesteEscrutinio = tr != null && an != null && tr.roundId == an.roundId

            if (an != null && an.electionStatus == 1) {
                when {
                    tr != null && votouNesteEscrutinio ->
                        col.addView(buildVoteStatusCard(tr, an.cargoNome, an.escrutinioNum))
                    ced != null && confirmingVote && selectedKind != 0 ->
                        col.addView(buildConfirmVoteCard(an.cargoNome, an.escrutinioNum))
                    ced != null ->
                        col.addView(buildBallotCard(ced, an.escrutinioNum))
                    else -> {
                        val card = makeCard()
                        card.addView(centeredText("Carregando lista de nomes…", 15f, TEXTO_SEC, bold = false))
                        col.addView(card)
                    }
                }
            } else {
                val card = makeCard()
                card.addView(makeCardTitle(if (an?.electionStatus == 3) "Eleição encerrada." else "Nenhuma votação aberta no momento."))
                if (an?.electionStatus != 3) {
                    card.addView(makeSubtext("Aguarde a Mesa abrir o próximo escrutínio."))
                }
                col.addView(card)
            }

            if (st.resultadosHistorico.isNotEmpty()) {
                for (res in st.resultadosHistorico.reversed()) {
                    col.addView(buildResultadoCard(res))
                }
            } else {
                st.resultado?.let { col.addView(buildResultadoCard(it)) }
            }
        }

        col.addView(makeFooterRow(
            leftLabel = "Sair",
            onLeft = { confirmExitDialog() },
            rightLabel = "Detalhes técnicos",
            onRight = { showingTechDetails = true; render() },
        ))
        return col
    }

    private fun buildTokenEntryCard(st: StateSnapshot): LinearLayout {
        val card = makeCard()
        card.addView(centeredText("Digite o seu token", 18f, Color.BLACK, bold = true))
        card.addView(centeredText("Use o código de 4 caracteres entregue no credenciamento.", 14f, TEXTO_SEC, bold = false))

        lateinit var continueBtn: Button
        val input = EditText(this).apply {
            hint = "Ex.: K7M9"
            setText(tokenDraft)
            gravity = Gravity.CENTER
            textSize = 26f
            typeface = Typeface.MONOSPACE
            setTypeface(typeface, Typeface.BOLD)
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_CAP_CHARACTERS or InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS
            filters = arrayOf(InputFilter.AllCaps(), InputFilter.LengthFilter(4))
            setPadding(dp(12), dp(14), dp(12), dp(14))
            background = roundedBox(FUNDO_PAGINA, Color.TRANSPARENT)
            setOnFocusChangeListener { _, hasFocus ->
                isTypingInput = hasFocus
                if (!hasFocus && pendingDeferredRender) render()
            }
            addTextChangedListener(object : TextWatcher {
                override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
                override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
                override fun afterTextChanged(s: Editable?) {
                    tokenDraft = (s?.toString() ?: "").trim().uppercase()
                    continueBtn.isEnabled = tokenDraft.length == 4
                    continueBtn.alpha = if (continueBtn.isEnabled) 1f else 0.45f
                }
            })
        }
        card.addView(input, LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(10), 0, dp(10)) })

        st.tokenValidation?.let { tv ->
            card.addView(centeredText(tv.message, 13f, if (tv.valid) VERDE_IPB else Color.parseColor("#B45309"), bold = true))
        }

        continueBtn = makePrimaryButton("Continuar") {
            val tok = input.text.toString().trim().uppercase()
            if (tok.length == 4) {
                isTypingInput = false
                savedToken = tok
                ble.voterValidateToken(tok)
                render()
            }
        }.apply {
            isEnabled = tokenDraft.length == 4
            alpha = if (isEnabled) 1f else 0.45f
        }
        card.addView(continueBtn)

        card.addView(makeSecondaryButton("Não tenho Token") {
            isTypingInput = false
            resetSolicitarUi()
            showingSolicitar = true
            render()
        })
        return card
    }

    private fun buildBallotCard(ced: CedulaSnapshot, escrutinio: Int): LinearLayout {
        val card = makeCard()

        val headerRow = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        val titles = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        }
        titles.addView(TextView(this).apply {
            text = "ESCRUTÍNIO $escrutinio"
            textSize = 11f
            setTextColor(TEXTO_SEC)
            setTypeface(null, Typeface.BOLD)
        })
        titles.addView(TextView(this).apply {
            text = ced.cargoNome
            textSize = 22f
            setTextColor(VERDE_IPB)
            setTypeface(null, Typeface.BOLD)
        })
        headerRow.addView(titles)
        headerRow.addView(makePill("● Aberta", VERDE_SUAVE, VERDE_IPB))
        card.addView(headerRow)

        if (ced.atribuicaoRef.isNotEmpty()) {
            card.addView(TextView(this).apply {
                text = "O que faz este cargo? Ler atribuições"
                textSize = 13f
                setTextColor(VERDE_IPB)
                setTypeface(null, Typeface.BOLD)
                setPadding(0, dp(8), 0, dp(4))
                setOnClickListener {
                    ble.atribuicaoPorRef(ced.atribuicaoRef)?.let { showAtribuicaoDialog(it) }
                }
            })
        }

        val optionsList = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        lateinit var voteBtn: Button

        fun rebuildOptions(query: String) {
            optionsList.removeAllViews()
            val q = query.trim().lowercase()
            val filtered = ced.votaveis.filter {
                q.isEmpty() || it.nome.lowercase().contains(q) || it.unidade.lowercase().contains(q)
            }
            for (v in filtered) {
                val chosen = selectedKind == 1 && selectedVoteeId == v.electorId
                optionsList.addView(makeOptionRow(v.nome, v.unidade, chosen) {
                    isTypingInput = false
                    selectedKind = 1
                    selectedVoteeId = v.electorId
                    selectedLabel = v.nome
                    selectedSubLabel = v.unidade
                    rebuildOptions(searchQuery)
                    voteBtn.isEnabled = true
                    voteBtn.alpha = 1f
                })
            }
            optionsList.addView(makeOptionRow("Voto em branco", "", selectedKind == 2) {
                isTypingInput = false
                selectedKind = 2
                selectedVoteeId = 0L
                selectedLabel = "Voto em branco"
                selectedSubLabel = ""
                rebuildOptions(searchQuery)
                voteBtn.isEnabled = true
                voteBtn.alpha = 1f
            })
            optionsList.addView(makeOptionRow("Anular voto", "", selectedKind == 3) {
                isTypingInput = false
                selectedKind = 3
                selectedVoteeId = 0L
                selectedLabel = "Anular voto"
                selectedSubLabel = ""
                rebuildOptions(searchQuery)
                voteBtn.isEnabled = true
                voteBtn.alpha = 1f
            })
        }

        val searchBox = EditText(this).apply {
            hint = "Buscar nome…"
            setText(searchQuery)
            textSize = 15f
            setPadding(dp(12), dp(10), dp(12), dp(10))
            background = roundedBox(FUNDO_PAGINA, Color.TRANSPARENT)
            setOnFocusChangeListener { _, hasFocus ->
                isTypingInput = hasFocus
                if (!hasFocus && pendingDeferredRender) render()
            }
            addTextChangedListener(object : TextWatcher {
                override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
                override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
                override fun afterTextChanged(s: Editable?) {
                    searchQuery = s?.toString() ?: ""
                    rebuildOptions(searchQuery)
                }
            })
        }
        card.addView(searchBox, LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(10), 0, dp(10)) })

        card.addView(optionsList)

        voteBtn = makePrimaryButton("Votar") {
            isTypingInput = false
            confirmingVote = true
            render()
        }.apply {
            isEnabled = selectedKind != 0
            alpha = if (isEnabled) 1f else 0.45f
        }
        rebuildOptions(searchQuery)
        card.addView(voteBtn)
        return card
    }

    private fun showAtribuicaoDialog(atrib: AtribuicaoSnapshot) {
        val body = buildString {
            append(atrib.ref)
            append("\n\n")
            for (item in atrib.itens) {
                append(item)
                append("\n\n")
            }
            if (atrib.nota.isNotEmpty()) append(atrib.nota)
        }
        AlertDialog.Builder(this)
            .setTitle("Atribuições do cargo")
            .setMessage(body.trim())
            .setPositiveButton("Fechar", null)
            .show()
    }

    private fun makeOptionRow(title: String, subtitle: String, selected: Boolean, onClick: () -> Unit): LinearLayout {
        val row = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(12), dp(12), dp(12), dp(12))
            background = roundedBox(
                if (selected) VERDE_SUAVE else FUNDO_PAGINA,
                if (selected) VERDE_IPB else Color.TRANSPARENT,
            )
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT,
            ).apply { setMargins(0, dp(4), 0, dp(4)) }
            setOnClickListener { onClick() }
        }
        row.addView(TextView(this).apply {
            text = if (selected) "●" else "○"
            textSize = 18f
            setTextColor(if (selected) VERDE_IPB else TEXTO_SEC)
            setPadding(0, 0, dp(12), 0)
        })
        val texts = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        }
        texts.addView(TextView(this).apply {
            text = title
            textSize = 16f
            setTextColor(Color.BLACK)
            if (selected) setTypeface(null, Typeface.BOLD)
        })
        if (subtitle.isNotEmpty()) {
            texts.addView(TextView(this).apply {
                text = subtitle
                textSize = 12f
                setTextColor(TEXTO_SEC)
            })
        }
        row.addView(texts)
        return row
    }

    private fun buildConfirmVoteCard(cargo: String, escrutinio: Int): LinearLayout {
        val card = makeCard()
        card.addView(centeredText("CONFIRA ANTES DE CONFIRMAR", 12f, TEXTO_SEC, bold = true))
        card.addView(centeredText("$cargo · ${escrutinio}º escrutínio", 14f, TEXTO_SEC, bold = false))
        card.addView(centeredText("Você está votando em", 14f, TEXTO_SEC, bold = false).apply {
            setPadding(0, dp(10), 0, dp(2))
        })
        card.addView(centeredText(selectedLabel, 24f, VERDE_IPB, bold = true))
        if (selectedSubLabel.isNotEmpty()) {
            card.addView(centeredText(selectedSubLabel, 14f, TEXTO_SEC, bold = false))
        }
        card.addView(makePrimaryButton("Confirmar voto") {
            confirmingVote = false
            ble.castVote(savedToken, selectedKind, selectedVoteeId.toInt())
        })
        card.addView(makeSecondaryButton("Voltar e mudar") {
            confirmingVote = false
            render()
        })
        return card
    }

    private fun buildVoteStatusCard(tr: VoteTrackerSnapshot, cargo: String, escrutinio: Int): LinearLayout {
        val card = makeCard()
        when {
            tr.pending -> {
                card.addView(centeredText("Enviando seu voto com sigilo…", 18f, VERDE_IPB, bold = true))
                card.addView(centeredText("Não feche o aplicativo até aparecer a confirmação.", 14f, TEXTO_SEC, bold = false))
                if (tr.qrVote.isNotEmpty()) {
                    card.addView(makeSecondaryButton("Sem sinal? Mostrar QR do voto") {
                        showContingencyQrDialog(tr.qrVote)
                    })
                }
            }
            tr.statusCode == 0 -> {
                card.addView(centeredText("✓", 42f, VERDE_IPB, bold = true))
                card.addView(centeredText("Você já votou! Obrigado.", 20f, VERDE_IPB, bold = true))
                card.addView(centeredText("$cargo · ${escrutinio}º escrutínio", 14f, TEXTO_SEC, bold = false))
                card.addView(centeredText("Seu voto foi registrado em sigilo. Aguarde a Mesa anunciar o resultado ou abrir o próximo cargo.", 13f, TEXTO_SEC, bold = false))
            }
            else -> {
                card.addView(centeredText(humanReceiptMessage(tr.statusCode), 16f, Color.parseColor("#B45309"), bold = true))
                if (tr.statusCode == 1) {
                    card.addView(makePrimaryButton("Trocar token") {
                        savedToken = ""
                        tokenDraft = ""
                        selectedKind = 0
                        render()
                    })
                }
            }
        }
        return card
    }

    private fun showContingencyQrDialog(qrVote: String) {
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(dp(20), dp(16), dp(20), dp(8))
        }
        makeQrBitmap(qrVote, 520)?.let { bmp ->
            box.addView(ImageView(this).apply { setImageBitmap(bmp) })
        }
        box.addView(centeredText("Mostre este código para a câmera da Mesa. Seu voto continua criptografado em sigilo.", 13f, TEXTO_SEC, bold = false))
        AlertDialog.Builder(this)
            .setTitle("QR Code do seu voto")
            .setView(box)
            .setPositiveButton("Fechar", null)
            .show()
    }

    // --- Cartão de Resultado ---

    private fun buildResultadoCard(res: ResultadoSnapshot): LinearLayout {
        val card = makeCard()
        card.addView(makeCardTitle("Resultado · ${res.cargoNome}"))
        card.addView(makeSubtext("${res.escrutinioNum}º escrutínio · Depositados: ${res.depositados} · Maioria: ${res.limiar}"))
        for (l in res.linhas) {
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                setPadding(0, dp(6), 0, dp(6))
            }
            val eleito = l.electorId == res.eleitoId
            val left = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
            }
            left.addView(TextView(this).apply {
                text = if (eleito) "${l.nome}  ·  Eleito" else l.nome
                textSize = 16f
                setTextColor(if (eleito) VERDE_IPB else Color.BLACK)
                if (eleito) setTypeface(null, Typeface.BOLD)
            })
            if (l.unidade.isNotEmpty()) {
                left.addView(TextView(this).apply {
                    text = l.unidade
                    textSize = 12f
                    setTextColor(TEXTO_SEC)
                })
            }
            row.addView(left)
            row.addView(TextView(this).apply {
                text = "${l.votos}"
                textSize = 18f
                setTextColor(VERDE_IPB)
                setTypeface(null, Typeface.BOLD)
            })
            card.addView(row)
        }
        if (res.brancos > 0 || res.nulos > 0) {
            card.addView(makeSubtext("Brancos: ${res.brancos} · Nulos: ${res.nulos}"))
        }
        return card
    }

    // --- Detalhes Técnicos (recolhido) ---

    private fun buildTechDetailsView(st: StateSnapshot): LinearLayout {
        val col = makeColumn()
        col.addView(makeSecondaryButton("← Voltar para a votação") {
            showingTechDetails = false
            render()
        })

        val tel = makeCard()
        tel.addView(makeCardTitle("Diagnóstico BLE Mesh"))
        tel.addView(TextView(this).apply {
            typeface = Typeface.MONOSPACE
            textSize = 12f
            val scanTxt = if (ble.isScanning) "ON" else "OFF"
            val advTxt = if (ble.isAdvertising) "ON" else "OFF"
            val lat = st.voteTracker?.let { "\nÚltimo recibo: ${it.statusText} (${it.latencyMs} ms, ${it.attempts}x)" } ?: ""
            text = "Papel: ${st.role} · Android ${Build.VERSION.RELEASE} (API ${Build.VERSION.SDK_INT})\n" +
                "Scan: $scanTxt · Adv: $advTxt · Pares: ${st.peers.size}\n" +
                "Pacotes RX: ${st.stats.packetsRx} · TX: ${st.stats.packetsTx} · Repassados (relay): ${st.stats.packetsRelayed}\n" +
                "Frames RX: ${st.stats.framesRx} · TX: ${st.stats.framesTx} · Erros: ${st.stats.errors}" +
                if (st.role == "board") "\nSegredos RAM ativos: ${st.stats.hasRoundSecrets}" else "" + lat
        })
        col.addView(tel)

        val peersCard = makeCard()
        peersCard.addView(makeCardTitle("Aparelhos conectados (${st.peers.size})"))
        if (st.peers.isEmpty()) {
            peersCard.addView(makeSubtext("Nenhum aparelho conectado."))
        } else {
            for (p in st.peers) {
                peersCard.addView(TextView(this).apply {
                    typeface = Typeface.MONOSPACE
                    textSize = 12f
                    text = "${p.peerId.take(16)} · MTU ${p.mtu} · RX ${p.framesRx} · TX ${p.framesTx}"
                })
            }
        }
        col.addView(peersCard)

        if (st.role == "board") {
            val mhCard = makeCard()
            mhCard.addView(makeCardTitle("Teste multi-hop (1 conexão direta)"))
            mhCard.addView(makeSubtext("Quando ativado, após o 1º celular conectar, a Mesa pausa scan/advertising para forçar o 3º celular a passar pelo 2º."))
            mhCard.addView(makeSecondaryButton(
                if (ble.limitToOneDirectPeer) "Desativar limite de 1 conexão (ATIVO)" else "Limitar Mesa a 1 conexão"
            ) {
                ble.limitToOneDirectPeer = !ble.limitToOneDirectPeer
            })
            col.addView(mhCard)

            val qrCard = makeCard()
            qrCard.addView(makeCardTitle("Colar QR de voto (V1:...)"))
            val qrInput = EditText(this).apply { hint = "V1:..."; textSize = 12f }
            qrCard.addView(qrInput)
            qrCard.addView(makePrimaryButton("Ingerir voto via QR") {
                val v = qrInput.text.toString().trim()
                if (v.isNotEmpty()) ble.boardIngestVoteQr(v)
            })
            col.addView(qrCard)
        }

        val actionsCard = makeCard()
        actionsCard.addView(makeSecondaryButton("Autoteste vetores v1") { ble.runVectorCheck() })
        ble.vectorCheck?.let { vc ->
            actionsCard.addView(TextView(this).apply {
                text = if (vc.ok) "Vetores v1: OK (${vc.checks.size} checks)" else "Falha: ${vc.error}"
                setTextColor(if (vc.ok) VERDE_IPB else Color.RED)
                setTypeface(null, Typeface.BOLD)
            })
        }
        actionsCard.addView(makeSecondaryButton("Copiar logs") { copyText("Logs BLE", ble.allLogsText()) })
        col.addView(actionsCard)

        val logCard = makeCard()
        logCard.addView(TextView(this).apply {
            typeface = Typeface.MONOSPACE
            textSize = 11f
            text = ble.allLogsText().ifEmpty { "(sem logs)" }
            setTextIsSelectable(true)
        })
        col.addView(logCard)
        return col
    }

    // --- Solicitação de acesso: Delegado (ADR-0017) ---

    private data class SolicitacaoGuardada(val salva: String, val pairingUri: String, val nome: String)

    private fun prefs() = getSharedPreferences("solicitacao_acesso", Context.MODE_PRIVATE)

    private fun savedSolicitacao(): SolicitacaoGuardada? {
        val p = prefs()
        val salva = p.getString("salva", "") ?: ""
        val uri = p.getString("pairing_uri", "") ?: ""
        if (salva.isEmpty() || uri.isEmpty()) return null
        return SolicitacaoGuardada(salva, uri, p.getString("nome", "") ?: "")
    }

    private fun clearSavedSolicitacao() {
        prefs().edit().clear().apply()
    }

    private fun resetSolicitarUi() {
        showingSolicitar = false
        solForaDoRol = false
        solDismissed = false
        solRolQuery = ""
        solNomeDraft = ""
        solLocalDraft = ""
        solNascDraft = ""
        solNatoDraft = false
    }

    /**
     * Mantém a Solicitação viva entre aberturas do app: guarda o pedido em
     * andamento, retoma-o ao parear de novo e, aprovada, entra sozinho e mostra
     * o Token uma única vez.
     */
    private fun syncSolicitacao(st: StateSnapshot) {
        if (!st.paired) return
        val sol = st.solicitacao
        if (sol == null) {
            val guardada = savedSolicitacao()
            if (guardada != null && !solRestoreTried && savedToken.isEmpty()) {
                solRestoreTried = true
                if (!ble.voterRestaurarSolicitacao(guardada.salva)) clearSavedSolicitacao()
            }
            return
        }
        if (sol.salva.isNotEmpty() && st.pairingUri.isNotEmpty()) {
            prefs().edit()
                .putString("salva", sol.salva)
                .putString("pairing_uri", st.pairingUri)
                .putString("nome", sol.nome)
                .apply()
        } else if (sol.status != "enviando" && sol.status != "pendente") {
            clearSavedSolicitacao()
        }
        if (sol.status == "aprovada" && sol.token.length == 4 && solTokenShown != sol.token) {
            solTokenShown = sol.token
            savedToken = sol.token
            tokenDraft = ""
            resetSolicitarUi()
            showTokenAprovadoDialog(sol.token)
        }
    }

    private fun showTokenAprovadoDialog(token: String) {
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(8), dp(20), dp(4))
        }
        box.addView(centeredText("Este é o seu código", 16f, Color.BLACK, bold = true))
        box.addView(makeCodeBadge(token))
        box.addView(centeredText("Ele aparece só agora. Guarde-o de cabeça: serve para entrar de novo em outro aparelho. Não mostre a ninguém.", 13f, TEXTO_SEC, bold = false))
        AlertDialog.Builder(this)
            .setTitle("Acesso aprovado")
            .setView(box)
            .setCancelable(false)
            .setPositiveButton("Entrar") { _, _ -> render() }
            .show()
    }

    private fun solicitacoesFechadasCard(st: StateSnapshot): LinearLayout? {
        val an = st.anuncio ?: return null
        val msg = when {
            an.electionStatus == 3 -> "A eleição está encerrada — procure a Mesa."
            !an.solicitacoesAbertas -> "A Mesa fechou as solicitações de acesso — procure a Mesa."
            else -> return null
        }
        return makeNoticeCard(msg)
    }

    private fun makeSolInput(hintTxt: String, value: String, type: Int = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_FLAG_CAP_WORDS, onChange: (String) -> Unit): EditText =
        EditText(this).apply {
            hint = hintTxt
            setText(value)
            inputType = type
            textSize = 15f
            setPadding(dp(12), dp(10), dp(12), dp(10))
            background = roundedBox(FUNDO_PAGINA, Color.TRANSPARENT)
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT,
            ).apply { setMargins(0, dp(6), 0, dp(6)) }
            setOnFocusChangeListener { _, hasFocus ->
                isTypingInput = hasFocus
                if (!hasFocus && pendingDeferredRender) render()
            }
            addTextChangedListener(object : TextWatcher {
                override fun beforeTextChanged(s: CharSequence?, start: Int, count: Int, after: Int) {}
                override fun onTextChanged(s: CharSequence?, start: Int, before: Int, count: Int) {}
                override fun afterTextChanged(s: Editable?) { onChange(s?.toString() ?: "") }
            })
        }

    private fun voltarParaToken() {
        isTypingInput = false
        resetSolicitarUi()
        render()
    }

    private fun buildRolSearchCard(st: StateSnapshot): LinearLayout {
        val card = makeCard()
        card.addView(centeredText("SOLICITAÇÃO DE ACESSO", 11f, TEXTO_SEC, bold = true))
        card.addView(centeredText("Encontre seu nome", 20f, VERDE_IPB, bold = true))
        card.addView(centeredText("Escolha seu nome no rol. A Mesa confere e aprova; depois disso você entra sozinho, sem digitar código.", 13f, TEXTO_SEC, bold = false))

        val fechado = solicitacoesFechadasCard(st)
        if (fechado != null) {
            card.addView(fechado)
            card.addView(makeSecondaryButton("Voltar") { voltarParaToken() })
            return card
        }

        val listBox = LinearLayout(this).apply { orientation = LinearLayout.VERTICAL }
        fun rebuild() {
            listBox.removeAllViews()
            if (st.rol.isEmpty()) {
                listBox.addView(makeSubtext("Recebendo o rol da Mesa…"))
                return
            }
            val q = normalizar(solRolQuery.trim())
            val itens = st.rol.filter { q.isEmpty() || normalizar(it.nome).contains(q) || normalizar(it.unidade).contains(q) }
            if (itens.isEmpty()) {
                listBox.addView(makeSubtext("Ninguém encontrado. Use \"Não estou na lista\" abaixo."))
                return
            }
            for (v in itens) {
                listBox.addView(makeOptionRow(v.nome, v.unidade, false) {
                    isTypingInput = false
                    val quem = if (v.unidade.isNotEmpty()) "${v.nome} (${v.unidade})" else v.nome
                    AlertDialog.Builder(this)
                        .setTitle("Confirmar que você é $quem?")
                        .setMessage("A Mesa recebe seu pedido e aprova. Pedir no nome de outra pessoa é falta grave e a Mesa é avisada.")
                        .setPositiveButton("Sou eu") { _, _ ->
                            solDismissed = false
                            ble.voterSolicitarAcesso(v.electorId)
                        }
                        .setNegativeButton("Cancelar", null)
                        .show()
                })
            }
        }
        card.addView(makeSolInput("Buscar seu nome ou igreja…", solRolQuery) {
            solRolQuery = it
            rebuild()
        })
        card.addView(listBox)
        rebuild()

        card.addView(makeSecondaryButton("Não estou na lista") {
            isTypingInput = false
            solForaDoRol = true
            render()
        })
        card.addView(makeSecondaryButton("Voltar, tenho Token") { voltarParaToken() })
        return card
    }

    private fun buildForaDoRolCard(st: StateSnapshot): LinearLayout {
        val card = makeCard()
        card.addView(centeredText("SOLICITAÇÃO DE ACESSO", 11f, TEXTO_SEC, bold = true))
        card.addView(centeredText("Não estou na lista", 20f, VERDE_IPB, bold = true))
        card.addView(centeredText("Informe seus dados. A Mesa confere, corrige se preciso e aprova.", 13f, TEXTO_SEC, bold = false))

        val fechado = solicitacoesFechadasCard(st)
        if (fechado != null) {
            card.addView(fechado)
            card.addView(makeSecondaryButton("Voltar") { voltarParaToken() })
            return card
        }

        val federado = st.anuncio?.foraDoRolPedeUnidade == true
        lateinit var enviarBtn: Button
        fun atualizarBotao() {
            val ok = solNomeDraft.isNotBlank() &&
                (!federado || ((solNatoDraft || solLocalDraft.isNotBlank()) && solNascDraft.isNotBlank()))
            enviarBtn.isEnabled = ok
            enviarBtn.alpha = if (ok) 1f else 0.45f
        }

        card.addView(makeSolInput("Nome completo", solNomeDraft) { solNomeDraft = it; atualizarBotao() })
        if (federado) {
            val localInput = makeSolInput("Sua igreja (Sociedade Local)", solLocalDraft) { solLocalDraft = it; atualizarBotao() }
            localInput.isEnabled = !solNatoDraft
            localInput.alpha = if (solNatoDraft) 0.45f else 1f
            card.addView(localInput)
            card.addView(makeSolInput("Nascimento (AAAA-MM-DD)", solNascDraft, InputType.TYPE_CLASS_DATETIME or InputType.TYPE_DATETIME_VARIATION_DATE) {
                solNascDraft = it
                atualizarBotao()
            })
            card.addView(CheckBox(this).apply {
                text = "Sou da Diretoria ou Secretário de Atividades (Nato)"
                isChecked = solNatoDraft
                setOnCheckedChangeListener { _, checked ->
                    solNatoDraft = checked
                    if (checked) solLocalDraft = ""
                    localInput.isEnabled = !checked
                    localInput.alpha = if (checked) 0.45f else 1f
                    if (checked) localInput.setText("")
                    atualizarBotao()
                }
            })
            card.addView(makeSubtext("Nato não precisa informar a igreja."))
        }

        enviarBtn = makePrimaryButton("Pedir acesso à Mesa") {
            isTypingInput = false
            solDismissed = false
            ble.voterSolicitarAcessoForaDoRol(
                nome = solNomeDraft.trim(),
                localNome = if (solNatoDraft) "" else solLocalDraft.trim(),
                nascimento = solNascDraft.trim(),
                nato = federado && solNatoDraft,
            )
        }
        card.addView(enviarBtn)
        atualizarBotao()

        card.addView(makeSecondaryButton("Voltar para o rol") {
            isTypingInput = false
            solForaDoRol = false
            render()
        })
        return card
    }

    private fun buildSolicitacaoStatusCard(st: StateSnapshot, sol: SolicitacaoSnapshot): LinearLayout {
        val card = makeCard()
        card.addView(centeredText("SOLICITAÇÃO DE ACESSO", 11f, TEXTO_SEC, bold = true))
        val aviso = Color.parseColor("#B45309")

        fun pedirDeNovo(foraDoRol: Boolean) {
            isTypingInput = false
            val nome = sol.nome
            resetSolicitarUi()
            showingSolicitar = true
            solDismissed = true
            solForaDoRol = foraDoRol
            if (foraDoRol) solNomeDraft = nome
            render()
        }

        when (sol.status) {
            "enviando" -> {
                card.addView(centeredText("Enviando seu pedido…", 20f, VERDE_IPB, bold = true))
                card.addView(centeredText(sol.nome, 15f, Color.BLACK, bold = true))
                card.addView(centeredText("Mantenha o Bluetooth ligado: o pedido segue de celular em celular até a Mesa.", 13f, TEXTO_SEC, bold = false))
            }
            "pendente" -> {
                card.addView(centeredText("Aguardando a Mesa", 22f, VERDE_IPB, bold = true))
                card.addView(centeredText(sol.nome, 15f, Color.BLACK, bold = true))
                card.addView(centeredText("Seu pedido chegou. Quando a Mesa aprovar, você entra sozinho e o código aparece aqui.", 13f, TEXTO_SEC, bold = false))
                card.addView(centeredText("Pode fechar o app: ao abrir de novo, você continua na fila.", 12f, TEXTO_SEC, bold = false))
                card.addView(makeSecondaryButton("Consultar a Mesa agora") { ble.voterConsultarSolicitacao() })
            }
            "aprovada" -> {
                card.addView(centeredText("Acesso aprovado", 20f, VERDE_IPB, bold = true))
                card.addView(centeredText("Abrindo o seu código…", 13f, TEXTO_SEC, bold = false))
            }
            "recusada" -> {
                card.addView(centeredText("Recusada — procure a Mesa", 20f, aviso, bold = true))
                card.addView(centeredText("A Mesa recusou sua solicitação de acesso. Procure a Mesa; se foi um engano, você pode pedir de novo.", 13f, TEXTO_SEC, bold = false))
                card.addView(makePrimaryButton("Pedir de novo") { pedirDeNovo(sol.foraDoRol) })
            }
            "duplicada" -> {
                card.addView(centeredText("Procure a Mesa", 20f, aviso, bold = true))
                card.addView(centeredText("Já existe uma solicitação ou credenciamento para ${sol.nome}. A Mesa foi avisada.", 13f, TEXTO_SEC, bold = false))
            }
            "fechada" -> {
                card.addView(centeredText("Solicitações fechadas", 20f, aviso, bold = true))
                card.addView(centeredText("A Mesa fechou as solicitações de acesso — procure a Mesa.", 13f, TEXTO_SEC, bold = false))
            }
            "encerrada" -> {
                card.addView(centeredText("Eleição encerrada", 20f, aviso, bold = true))
                card.addView(centeredText("A eleição está encerrada — procure a Mesa.", 13f, TEXTO_SEC, bold = false))
            }
            else -> { // invalida
                card.addView(centeredText("Faltam dados", 20f, aviso, bold = true))
                card.addView(centeredText(
                    if (st.anuncio?.foraDoRolPedeUnidade == true)
                        "Informe a sua igreja e o nascimento (ou marque Nato) e peça de novo."
                    else "Confira o nome e peça de novo.",
                    13f, TEXTO_SEC, bold = false,
                ))
                card.addView(makePrimaryButton("Corrigir e pedir de novo") { pedirDeNovo(true) })
            }
        }
        if (sol.status != "pendente" && sol.status != "enviando" && sol.status != "aprovada") {
            card.addView(makeSecondaryButton("Tenho Token") {
                isTypingInput = false
                resetSolicitarUi()
                solDismissed = true
                render()
            })
        }
        return card
    }

    /** "2026-11-30 18:21:49" → "18:21" (a fila mostra só a hora, como os alertas). */
    private fun horaCurta(s: String): String =
        Regex("""\b(\d{2}:\d{2})(:\d{2})?\b""").find(s)?.groupValues?.get(1) ?: s

    private fun normalizar(s: String): String =
        java.text.Normalizer.normalize(s, java.text.Normalizer.Form.NFD)
            .replace(Regex("\\p{Mn}+"), "")
            .lowercase()

    // --- Solicitação de acesso: Mesa (ADR-0017) ---

    private fun buildSolicitacoesFilaCard(board: BoardManagementSnapshot): LinearLayout {
        val termos = board.termos
        val card = makeCard()
        val top = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
        }
        val pend = board.solicitacoes.size
        top.addView(makeCardTitle(if (pend > 0) "Solicitações de acesso · $pend" else "Solicitações de acesso").apply {
            layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f)
        })
        top.addView(Switch(this).apply {
            text = if (board.solicitacoesAbertas) "Abertas " else "Fechadas "
            textSize = 13f
            setTextColor(if (board.solicitacoesAbertas) VERDE_IPB else TEXTO_SEC)
            setTypeface(null, Typeface.BOLD)
            isChecked = board.solicitacoesAbertas
            setOnCheckedChangeListener { _, checked ->
                isTypingInput = false
                ble.boardDefinirRecebimentoSolicitacoes(checked)
            }
        })
        card.addView(top)

        for (al in board.alertasSolicitacao) {
            val quem = if (termos.usaUnidades && al.localNome.isNotEmpty()) "${al.nome} (${al.localNome})" else al.nome
            val n = makeNoticeCard("Tentativa repetida para $quem às ${al.criadoEm} — alguém pode estar usando o nome de outra pessoa.")
            n.addView(makeSecondaryButton("Ok, ciente") {
                isTypingInput = false
                ble.boardDispensarAlertaSolicitacao(al.id)
            })
            card.addView(n)
        }

        if (board.solicitacoes.isEmpty()) {
            card.addView(makeSubtext(
                if (board.solicitacoesAbertas) "Nenhuma solicitação pendente. Quem não tem Token pode pedir pelo celular."
                else "Recebimento fechado: pedidos novos são recusados. Ligue para voltar a receber."
            ))
        }

        for (sol in board.solicitacoes) {
            val row = LinearLayout(this).apply {
                orientation = LinearLayout.VERTICAL
                setPadding(0, dp(10), 0, dp(10))
            }
            row.addView(TextView(this).apply {
                text = sol.nome
                textSize = 15f
                setTextColor(Color.BLACK)
                setTypeface(null, Typeface.BOLD)
            })
            val det = listOfNotNull(
                if (termos.usaUnidades) (if (sol.nato) "Nato" else sol.localNome.ifEmpty { null }) else null,
                sol.nascimento.ifEmpty { null },
                horaCurta(sol.criadoEm).ifEmpty { null },
                if (sol.noRol) "no rol" else "fora do rol — confira antes de aprovar",
            ).joinToString(" · ")
            row.addView(TextView(this).apply {
                text = det
                textSize = 12f
                setTextColor(if (sol.noRol) TEXTO_SEC else Color.parseColor("#92400E"))
            })
            val btns = LinearLayout(this).apply { orientation = LinearLayout.HORIZONTAL }
            btns.addView(makePrimaryButton(if (sol.noRol) "Aprovar" else "Conferir e aprovar") {
                isTypingInput = false
                if (sol.noRol) ble.boardAprovarSolicitacao(sol.id) else showEditarSolicitacaoDialog(sol, termos)
            }.apply {
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                    setMargins(0, dp(4), dp(6), 0)
                }
            })
            btns.addView(makeSecondaryButton("Recusar") {
                isTypingInput = false
                AlertDialog.Builder(this)
                    .setTitle("Recusar a solicitação de ${sol.nome}?")
                    .setMessage("A pessoa é avisada no celular e pode pedir de novo.")
                    .setPositiveButton("Recusar") { _, _ -> ble.boardRecusarSolicitacao(sol.id) }
                    .setNegativeButton("Cancelar", null)
                    .show()
            }.apply {
                layoutParams = LinearLayout.LayoutParams(0, LinearLayout.LayoutParams.WRAP_CONTENT, 1f).apply {
                    setMargins(dp(6), dp(4), 0, 0)
                }
            })
            row.addView(btns)
            card.addView(View(this).apply {
                setBackgroundColor(BORDA)
                layoutParams = LinearLayout.LayoutParams(LinearLayout.LayoutParams.MATCH_PARENT, dp(1))
            })
            card.addView(row)
        }
        return card
    }

    private fun showEditarSolicitacaoDialog(sol: SolicitacaoFilaSnapshot, termos: TerminologiaSnapshot) {
        val box = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setPadding(dp(20), dp(12), dp(20), dp(4))
        }
        box.addView(makeSubtext("Pedido fora do rol (${horaCurta(sol.criadoEm)}). Confira e corrija; ao aprovar, a pessoa entra no rol e é credenciada."))
        val nomeEdit = EditText(this).apply { hint = "Nome completo"; setText(sol.nome) }
        box.addView(nomeEdit)
        var localEdit: EditText? = null
        var natoCheck: CheckBox? = null
        if (termos.usaUnidades) {
            localEdit = EditText(this).apply { hint = termos.unidade; setText(sol.localNome) }
            natoCheck = CheckBox(this).apply { text = "Delegado nato"; isChecked = sol.nato }
            box.addView(localEdit)
            box.addView(natoCheck)
        }
        val nascEdit = EditText(this).apply { hint = "Nascimento (AAAA-MM-DD)"; setText(sol.nascimento) }
        box.addView(nascEdit)

        AlertDialog.Builder(this)
            .setTitle("Conferir ${sol.nome}")
            .setView(box)
            .setPositiveButton("Incluir e aprovar") { _, _ ->
                val nome = nomeEdit.text.toString().trim()
                if (nome.isEmpty()) {
                    toast("Informe o nome.")
                    return@setPositiveButton
                }
                val nato = natoCheck?.isChecked == true
                ble.boardAprovarSolicitacaoEditada(
                    id = sol.id,
                    nome = nome,
                    localNome = if (nato) "" else localEdit?.text?.toString()?.trim() ?: "",
                    nascimento = nascEdit.text.toString().trim(),
                    nato = nato,
                )
            }
            .setNegativeButton("Cancelar", null)
            .show()
    }

    private fun showConflitoDialog(c: ConflitoSolicitacaoSnapshot) {
        val quando = c.credenciadoPorSolicitacaoEm.ifEmpty { "—" }
        AlertDialog.Builder(this)
            .setTitle("${c.nome} já entrou")
            .setMessage(
                "Este nome foi credenciado por Solicitação às $quando.\n\n" +
                    "Se esta é a pessoa real, reemita o Token. A presença não sobe: se quem pediu no lugar dela votar, a conferência (depositados > presentes) acusa."
            )
            .setPositiveButton("Reemitir Token") { _, _ ->
                val tok = ble.boardReemitirToken()
                if (tok.isNotEmpty()) showIssuedTokenDialog("Token reemitido — ${c.nome}", tok)
            }
            .setNegativeButton("Cancelar", null)
            .show()
    }

    // --- Helpers visuais ---

    private fun ambitoLabel(a: String): String = when (a) {
        "local" -> "Local (Plenária)"
        "federacao" -> "Federação"
        "sinodal" -> "Confederação Sinodal"
        "nacional" -> "Confederação Nacional"
        else -> a
    }

    private fun humanReceiptMessage(code: Int): String = when (code) {
        1 -> "Esse token não foi reconhecido pela Mesa. Confira o código entregue no credenciamento."
        2 -> "Esse token já foi utilizado neste escrutínio."
        3 -> "Este escrutínio já foi encerrado pela Mesa."
        4 -> "Opção escolhida inválida para este escrutínio."
        else -> "Não foi possível registrar seu voto. Tente novamente."
    }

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
        setPadding(dp(20), dp(16), dp(20), dp(32))
    }

    private fun makeCard(): LinearLayout = LinearLayout(this).apply {
        orientation = LinearLayout.VERTICAL
        setPadding(dp(18), dp(18), dp(18), dp(18))
        background = roundedBox(Color.WHITE, BORDA, radiusDp = 16)
        layoutParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(8), 0, dp(8)) }
    }

    private fun makeNoticeCard(msg: String): LinearLayout = LinearLayout(this).apply {
        orientation = LinearLayout.VERTICAL
        setPadding(dp(16), dp(14), dp(16), dp(14))
        background = roundedBox(Color.parseColor("#FEF3C7"), Color.parseColor("#F59E0B"), radiusDp = 12)
        layoutParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(6), 0, dp(6)) }
        addView(TextView(this@MainActivity).apply {
            text = msg
            textSize = 14f
            setTextColor(Color.parseColor("#92400E"))
            setTypeface(null, Typeface.BOLD)
        })
    }

    private fun makeCodeBadge(code: String): TextView = TextView(this).apply {
        text = code
        textSize = 36f
        typeface = Typeface.MONOSPACE
        setTypeface(typeface, Typeface.BOLD)
        letterSpacing = 0.2f
        setTextColor(VERDE_IPB)
        gravity = Gravity.CENTER
        setPadding(dp(20), dp(10), dp(20), dp(10))
        background = roundedBox(VERDE_SUAVE, Color.TRANSPARENT, radiusDp = 12)
        layoutParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.WRAP_CONTENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply {
            gravity = Gravity.CENTER_HORIZONTAL
            setMargins(0, dp(10), 0, dp(12))
        }
    }

    private fun makePill(label: String, bg: Int, fg: Int): TextView = TextView(this).apply {
        text = label
        textSize = 12f
        setTextColor(fg)
        setTypeface(null, Typeface.BOLD)
        setPadding(dp(10), dp(4), dp(10), dp(4))
        background = roundedBox(bg, Color.TRANSPARENT, radiusDp = 20)
    }

    private fun makeCardTitle(txt: String): TextView = TextView(this).apply {
        text = txt
        textSize = 17f
        setTextColor(VERDE_IPB)
        setTypeface(null, Typeface.BOLD)
        setPadding(0, 0, 0, dp(4))
    }

    private fun makeSubtext(txt: String): TextView = TextView(this).apply {
        text = txt
        textSize = 13f
        setTextColor(TEXTO_SEC)
        setPadding(0, dp(2), 0, dp(6))
    }

    private fun centeredText(txt: String, size: Float, color: Int, bold: Boolean): TextView = TextView(this).apply {
        text = txt
        textSize = size
        setTextColor(color)
        if (bold) setTypeface(null, Typeface.BOLD)
        gravity = Gravity.CENTER_HORIZONTAL
        setPadding(0, dp(3), 0, dp(3))
    }

    private fun makeErrorText(txt: String): TextView = TextView(this).apply {
        text = txt
        textSize = 13f
        setTextColor(Color.parseColor("#B91C1C"))
        gravity = Gravity.CENTER_HORIZONTAL
        setPadding(0, dp(6), 0, dp(6))
    }

    private fun makePrimaryButton(label: String, onClick: () -> Unit): Button = Button(this).apply {
        text = label
        isAllCaps = false
        textSize = 16f
        setTextColor(Color.WHITE)
        setTypeface(null, Typeface.BOLD)
        background = roundedBox(VERDE_IPB, Color.TRANSPARENT, radiusDp = 12)
        setPadding(dp(16), dp(14), dp(16), dp(14))
        layoutParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(8), 0, dp(4)) }
        setOnClickListener { onClick() }
    }

    private fun makeSecondaryButton(label: String, onClick: () -> Unit): Button = Button(this).apply {
        text = label
        isAllCaps = false
        textSize = 15f
        setTextColor(VERDE_IPB)
        setTypeface(null, Typeface.BOLD)
        background = roundedBox(Color.WHITE, VERDE_IPB, radiusDp = 12)
        setPadding(dp(16), dp(12), dp(16), dp(12))
        layoutParams = LinearLayout.LayoutParams(
            LinearLayout.LayoutParams.MATCH_PARENT,
            LinearLayout.LayoutParams.WRAP_CONTENT,
        ).apply { setMargins(0, dp(8), 0, dp(4)) }
        setOnClickListener { onClick() }
    }

    private fun makeFooterLink(label: String, onClick: () -> Unit): TextView = TextView(this).apply {
        text = label
        textSize = 13f
        setTextColor(TEXTO_SEC)
        gravity = Gravity.CENTER_HORIZONTAL
        setPadding(dp(12), dp(18), dp(12), dp(8))
        setOnClickListener { onClick() }
    }

    private fun makeFooterRow(leftLabel: String, onLeft: () -> Unit, rightLabel: String, onRight: () -> Unit): LinearLayout =
        LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER
            setPadding(0, dp(14), 0, dp(8))
            addView(TextView(this@MainActivity).apply {
                text = leftLabel
                textSize = 14f
                setTextColor(TEXTO_SEC)
                setTypeface(null, Typeface.BOLD)
                setPadding(dp(14), dp(8), dp(14), dp(8))
                setOnClickListener { onLeft() }
            })
            addView(TextView(this@MainActivity).apply {
                text = "·"
                textSize = 14f
                setTextColor(TEXTO_SEC)
            })
            addView(TextView(this@MainActivity).apply {
                text = rightLabel
                textSize = 13f
                setTextColor(TEXTO_SEC)
                setPadding(dp(14), dp(8), dp(14), dp(8))
                setOnClickListener { onRight() }
            })
        }

    private fun roundedBox(fill: Int, stroke: Int, radiusDp: Int = 10): GradientDrawable =
        GradientDrawable().apply {
            setColor(fill)
            cornerRadius = dp(radiusDp).toFloat()
            if (stroke != Color.TRANSPARENT) setStroke(dp(1), stroke)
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
