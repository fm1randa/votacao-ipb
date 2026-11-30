# Votação IPB — App Nativo v2 (iOS + Android · BLE Mesh)

Aplicativo nativo oficial da v2 ([ADR-0016](../docs/adr/0016-votacao-offline-ble-mesh.md), [protocolo-ble.md](../docs/protocolo-ble.md), [issue #21](https://github.com/fm1randa/votacao-ipb/issues/21)) para eleições por escrutínio secreto das Sociedades Internas da IPB **100% offline usando apenas celulares**, sobre o **motor Go único** (`internal/blebridge/` + `internal/bleproto/` + `internal/store/`).

## O que o app entrega

- **Para Delegados / Sócios Ativos:**
  - Entrada simples por **descoberta automática** (conferindo o código de 4 dígitos com a Mesa) ou **leitura do QR Code** da Mesa pela câmera.
  - **Validação antecipada de Token** (`VALIDAR_TOKEN` 74B E2EE) no credenciamento.
  - Consulta offline das **atribuições do cargo no GTSI** (*"O que faz este cargo? Ler atribuições"*).
  - Cédula com busca de nomes, **Voto em branco**, **Anular voto**, tela de confirmação em 2 passos, recibo anônimo, **QR Code de contingência** (`V1:...`) e histórico dos resultados apurados.
  - Papel duplo BLE (Central + Peripheral) em segundo plano para repassar pacotes pela malha sem que o votante precise configurar nada.
- **Para a Mesa:**
  - **Gerenciador de Eleições** persistido em SQLite (um `.db` por Eleição — ADR-0012), preservando as chaves BLE (mesmo código de 4 dígitos) ao reabrir uma Eleição.
  - Configuração real por **Âmbito** (`Local`, `Federação`, `Sinodal`, `Nacional`) × **Sociedade Interna** (`UMP`, `UPA`, `UPH`, `SAF`, `UCP`) com vocabulário e presets de cargos do GTSI.
  - **Credenciamento / Chamada** com medidor de **Quórum**, **Declaração de Abertura**, entrega de **Token** de 4 caracteres, controle de presença e **Reemissão de Token** (ADR-0002).
  - **Votação** cargo por cargo (1º, 2º e 3º escrutínios), progresso sem placar parcial (ADR-0001), encerramento com apuração + limpeza de segredos em RAM (ADR-0013), **Desfazer** (ADR-0006) e câmera para **ler QR de contingência** (`V1:...`).
  - **Ata / Relatório** com Diretoria Eleita e compartilhamento nativo (WhatsApp, PDF, e-mail, impressão).

---

## Compilar e instalar no iOS (`app.votacao.ipb`)

```bash
./mobile/build-ios.sh
cd mobile/ios && xcodegen generate

# Testes unitários Swift Testing no simulador
xcodebuild test -project VotacaoBleSpike.xcodeproj -scheme VotacaoBleSpike \
  -destination 'platform=iOS Simulator,name=iPhone 17'
```

Para instalar em um iPhone físico, abra `mobile/ios/VotacaoBleSpike.xcodeproj` no Xcode, selecione seu Team em **Signing & Capabilities** e execute (**⌘R**).

---

## Compilar e instalar no Android (`app.votacao.ipb`)

```bash
./mobile/build-android.sh
cd mobile/android
JAVA_HOME=/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home \
  ANDROID_HOME=~/Library/Android/sdk \
  ./gradlew assembleDebug

adb install -r app/build/outputs/apk/debug/app-debug.apk
```

> **Android 11 (API 30):** mantenha a **Localização (GPS)** ligada para que o scan BLE descubra o iPhone.

---

## Teste E2E físico automatizado (`iPhone ↔ Android 11`)

```bash
python3 mobile/run-e2e-hardware.py
```
