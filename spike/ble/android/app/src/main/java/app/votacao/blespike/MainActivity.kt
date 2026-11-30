package app.votacao.blespike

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
import android.widget.Button
import android.widget.EditText
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AppCompatActivity
import androidx.core.app.ActivityCompat
import androidx.core.content.ContextCompat
import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter

/**
 * Interface simples e amigável para pessoas leigas, alinhada à identidade
 * visual da IPB (ADR-0004) e ao vocabulário do GTSI (GLOSSARY.md).
 * Diagnóstico BLE/Relay/Logs fica recolhido em "Detalhes técnicos".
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
    private var showingTechDetails = false

    // Estado da jornada simples do Delegado
    private var savedToken = ""
    private var tokenDraft = ""
    private var searchQuery = ""
    private var selectedKind = 0 // 0=nada, 1=candidato, 2=branco, 3=nulo
    private var selectedVoteeId = 0L
    private var selectedLabel = ""
    private var selectedSubLabel = ""
    private var confirmingVote = false

    // Controle para não derrubar o teclado enquanto o usuário digita token/busca
    private var isTypingInput = false
    private var pendingDeferredRender = false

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
        selectedKind = 0
        selectedVoteeId = 0L
        selectedLabel = ""
        selectedSubLabel = ""
        confirmingVote = false
        showingTechDetails = false
        isTypingInput = false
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

        rootContainer.removeAllViews()
        val body = when {
            showingTechDetails -> buildTechDetailsView(st)
            st.role == "idle" -> buildIdleView()
            st.role == "board" -> buildBoardView(st)
            else -> buildVoterView(st)
        }
        rootContainer.addView(wrapScroll(body))
    }

    // --- Cabeçalho com logo IPB ---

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
            text = "Votação por escrutínio secreto,\nsem precisar de internet."
            textSize = 15f
            setTextColor(TEXTO_SEC)
            gravity = Gravity.CENTER_HORIZONTAL
            setPadding(0, 0, 0, dp(16))
        })

        if (!ble.isBluetoothEnabled()) {
            col.addView(makeNoticeCard("Ligue o Bluetooth do celular para participar da votação."))
        }
        if (!ble.isLocationEnabledForScan()) {
            val aviso = makeNoticeCard("Ative a Localização do celular para encontrar a eleição por perto.")
            aviso.addView(makeSecondaryButton("Ativar Localização") {
                startActivity(Intent(Settings.ACTION_LOCATION_SOURCE_SETTINGS))
            })
            col.addView(aviso)
        }

        val card = makeCard()
        card.addView(makePrimaryButton("Entrar para votar") {
            ensurePermissionsThen { ble.startVoter("") }
        })
        card.addView(makeSecondaryButton("Abrir eleição (Mesa)") {
            ensurePermissionsThen { ble.startBoard() }
        })
        col.addView(card)

        if (ble.lastError.isNotEmpty()) {
            col.addView(makeErrorText(ble.lastError))
        }

        col.addView(makeFooterLink("Detalhes técnicos") {
            showingTechDetails = true
            render()
        })
        return col
    }

    // --- Fluxo do Delegado ---

    private fun buildVoterView(st: StateSnapshot): LinearLayout {
        val col = makeColumn()
        val entidade = st.anuncio?.entidadeNome
        addBrandHeader(col, entidade, if (entidade != null) "Área do Delegado" else "Entrar na eleição")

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
            col.addView(buildTokenEntryCard())
        } else {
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
                card.addView(makeCardTitle("Nenhuma votação aberta no momento."))
                card.addView(makeSubtext("Aguarde a Mesa abrir o próximo escrutínio."))
                col.addView(card)
            }

            st.resultado?.let { col.addView(buildResultadoCard(it)) }
        }

        col.addView(makeFooterRow(
            leftLabel = "Sair",
            onLeft = { confirmExitDialog() },
            rightLabel = "Detalhes técnicos",
            onRight = { showingTechDetails = true; render() },
        ))
        return col
    }

    private fun buildTokenEntryCard(): LinearLayout {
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
        ).apply { setMargins(0, dp(10), 0, dp(12)) })

        continueBtn = makePrimaryButton("Continuar") {
            val tok = input.text.toString().trim().uppercase()
            if (tok.length == 4) {
                isTypingInput = false
                savedToken = tok
                render()
            }
        }.apply {
            isEnabled = tokenDraft.length == 4
            alpha = if (isEnabled) 1f else 0.45f
        }
        card.addView(continueBtn)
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

        val optionsList = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
        }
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
        ).apply { setMargins(0, dp(12), 0, dp(10)) })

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

    // --- Fluxo da Mesa ---

    private fun buildBoardView(st: StateSnapshot): LinearLayout {
        val col = makeColumn()
        addBrandHeader(col, st.anuncio?.entidadeNome ?: "Eleição", "Mesa da Eleição")

        if (st.sas.isNotEmpty()) {
            val codeCard = makeCard()
            codeCard.addView(centeredText("Código da eleição (informe aos delegados)", 14f, TEXTO_SEC, bold = false))
            codeCard.addView(makeCodeBadge(st.sas))
            col.addView(codeCard)
        }

        st.anuncio?.let { an ->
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
            headerRow.addView(
                makePill(
                    if (an.electionStatus == 1) "● Aberta" else "Encerrada",
                    if (an.electionStatus == 1) VERDE_SUAVE else FUNDO_PAGINA,
                    if (an.electionStatus == 1) VERDE_IPB else TEXTO_SEC,
                )
            )
            card.addView(headerRow)

            card.addView(TextView(this).apply {
                text = "${an.votaramCount} de ${an.presentesCount} votaram"
                textSize = 20f
                setTextColor(Color.BLACK)
                setTypeface(null, Typeface.BOLD)
                setPadding(0, dp(10), 0, dp(4))
            })

            if (an.electionStatus == 1) {
                card.addView(makeSubtext("Por sigilo do escrutínio, o placar só aparece após encerrar."))
                card.addView(makePrimaryButton("Encerrar votação e apurar") { ble.boardCloseRound() })
            } else {
                card.addView(makePrimaryButton("Abrir próximo escrutínio") { ble.boardOpenNextRound() })
            }
            col.addView(card)
        }

        st.resultado?.let { col.addView(buildResultadoCard(it)) }

        if (st.spikeTokens.isNotEmpty()) {
            val card = makeCard()
            card.addView(makeCardTitle("Tokens de credenciamento"))
            card.addView(makeSubtext("Entregue um código diferente para cada celular testar o voto:"))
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
                    setPadding(dp(8), dp(4), dp(4), dp(4))
                    setOnClickListener { copyText("Token", t.token) }
                })
                card.addView(row)
            }
            col.addView(card)
        }

        col.addView(makeFooterRow(
            leftLabel = "Encerrar sessão",
            onLeft = { exitSession() },
            rightLabel = "Detalhes técnicos",
            onRight = { showingTechDetails = true; render() },
        ))
        return col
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

    // --- Tela recolhida de Detalhes Técnicos (diagnóstico / multi-hop / logs) ---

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
            qrCard.addView(makeCardTitle("Fallback QR de voto (V1:...)"))
            val qrInput = EditText(this).apply { hint = "V1:..."; textSize = 12f }
            qrCard.addView(qrInput)
            qrCard.addView(makePrimaryButton("Ingerir voto via QR") {
                val v = qrInput.text.toString().trim()
                if (v.isNotEmpty()) ble.boardIngestVoteQr(v)
            })
            col.addView(qrCard)
        }

        st.voteTracker?.qrVote?.takeIf { it.isNotEmpty() }?.let { qr ->
            val qrCard = makeCard()
            qrCard.addView(makeCardTitle("QR de contingência do voto"))
            makeQrBitmap(qr, 340)?.let { bmp ->
                qrCard.addView(ImageView(this).apply { setImageBitmap(bmp) })
            }
            qrCard.addView(makeSecondaryButton("Copiar string V1:") { copyText("QR Voto", qr) })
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

    // --- Helpers visuais ---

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
            LinearLayout.LayoutParams.MATCH_PARENT,
        )
        addView(child)
    }

    private fun makeColumn(): LinearLayout = LinearLayout(this).apply {
        orientation = LinearLayout.VERTICAL
        setPadding(dp(20), dp(20), dp(20), dp(32))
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
