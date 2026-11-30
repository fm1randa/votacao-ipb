# Spike BLE Mesh — Fase 2 (iOS + Android)

Apps de validação física da **Fase 2** ([issue #21](https://github.com/fm1randa/votacao-ipb/issues/21), [ADR-0016](../../docs/adr/0016-votacao-offline-ble-mesh.md), [protocolo-ble.md](../../docs/protocolo-ble.md)) para testar **Android 11 ↔ iOS 27** 100% offline sobre o **motor Go único** (`internal/blebridge/` + `internal/bleproto/` + `internal/store/`).

## Arquitetura do spike

- **Motor Go único (`internal/blebridge/` + `spike/ble/cbridge/`):**
  - Modo **Mesa**: sobe um banco SQLite WAL real com 20 delegados credenciados (cédula ~900–1100 bytes para forçar fragmentação GATT), gera chaves `Ed25519 + X25519`, abre o 1º escrutínio de Presidente e expõe 6 tokens de teste na tela.
  - Modo **Delegado / Relay**: roda com **papel duplo BLE (Central + Peripheral)** usando `bleproto.RelayNode`, permitindo testar tanto **2 celulares (Mesa ↔ Delegado)** quanto **3+ celulares (Mesa ↔ Relay ↔ Delegado)**.
  - Cifragem E2EE (`VOTO_ENVELOPE`, 87B), recibos anônimos com medição de latência (ms), retransmissão idempotente automática, encerramento de escrutínio com limpeza de segredos em RAM (ADR-0013) e fallback óptico QR Code (`V1:...`).
- **iOS (`spike/ble/ios/`):** Swift 6 + SwiftUI + `CoreBluetooth` (`CBCentralManager` + `CBPeripheralManager`) linkando `VotacaoBle.xcframework` (`c-archive`).
- **Android (`spike/ble/android/`):** Kotlin + `BluetoothGatt` / `BluetoothGattServer` / `BluetoothLeAdvertiser` / `BluetoothLeScanner` endurecido para **Android 11 (API 30)** e API 31+, linkando `libvotacao_ble.so` (`arm64-v8a` e `armeabi-v7a`) via JNI.

---

## 1. Compilar e instalar no iPhone (iOS 17..27)

```bash
# 1) Compila o motor Go para iOS (device + simulator)
./spike/ble/build-ios.sh

# 2) (Opcional) Regenera o projeto Xcode a partir do project.yml
cd spike/ble/ios && xcodegen generate

# 3) Roda os testes Swift Testing no simulador (inclui vectors_v1.json)
xcodebuild test -project VotacaoBleSpike.xcodeproj -scheme VotacaoBleSpike \
  -destination 'platform=iOS Simulator,name=iPhone 17'
```

Para instalar no iPhone físico:
1. Abra `spike/ble/ios/VotacaoBleSpike.xcodeproj` no Xcode (`open spike/ble/ios/VotacaoBleSpike.xcodeproj`).
2. Em **Signing & Capabilities**, selecione seu **Team** (ou passe `DEVELOPMENT_TEAM=<ID>` via `xcodebuild`).
3. Selecione o iPhone conectado e clique em **Run** (⌘R).

---

## 2. Compilar e instalar no Android 11 (API 30)

```bash
# 1) Compila libvotacao_ble.so (arm64-v8a + armeabi-v7a) com o Android NDK
./spike/ble/build-android.sh

# 2) Gera o APK de debug (use JDK 17 ou 21)
cd spike/ble/android
JAVA_HOME=/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home \
  ANDROID_HOME=~/Library/Android/sdk \
  ./gradlew assembleDebug

# 3) Instala no Android 11 conectado via USB (Depuração USB ligada)
adb install -r app/build/outputs/apk/debug/app-debug.apk
```

> **Atenção no Android 11 (API 30):** o sistema exige **Localização (GPS) ligada** nas configurações rápidas para que o `BluetoothLeScanner` enxergue anúncios BLE do iPhone (além da permissão de Localização precisa). O próprio app mostra um aviso vermelho se a Localização estiver desligada.

---

## 3. Roteiro de teste físico (Android 11 ↔ iOS 27)

Coloque os dois celulares em **Modo Avião + apenas Bluetooth ligado** (no Android 11, mantenha também a Localização ligada).

### Cenário A — iPhone como Mesa ↔ Android 11 como Delegado
1. Em ambos os celulares, toque em **Executar autoteste `vectors_v1.json`** (deve aprovar os 5 checks).
2. No **iPhone**, toque em **Iniciar como Mesa (Autoridade)**. Anote o **SAS de 4 dígitos** e um dos **Tokens de teste** exibidos.
3. No **Android 11**, deixe a URI vazia e toque em **Iniciar como Delegado / Relay**.
4. Em poucos segundos, o Android 11 descobre o iPhone via BLE e exibe **Mesa descoberta · SAS XXXX**. Confirme se o SAS bate e toque em **Confirmar Mesa**.
5. Verifique na tela do Android 11 que a **Cédula com 20 votáveis** (~1 KB fragmentado via GATT) chegou completa.
6. Digite um token da lista da Mesa, escolha um candidato e toque em **Enviar Voto Cifrado (87B E2EE)**.
7. Confira:
   - No **Android 11**: o cartão **Recibo do Voto** muda para **ACEITO** com a **latência em ms** (meta < 5000 ms).
   - No **iPhone (Mesa)**: o contador sobe para `1 / 20 votaram` **sem exibir placar parcial** (ADR-0001).
   - Teste voto duplicado com o mesmo token -> recebe **JA_VOTOU**.
8. No **iPhone (Mesa)**, toque em **Encerrar escrutínio**:
   - Confira o selo **Segredos em RAM zerados (ADR-0013)**.
   - Confira no **Android 11** a chegada automática do **Resultado Assinado** com a apuração.

### Cenário B — Sentido inverso (Android 11 como Mesa ↔ iPhone como Delegado)
Repita os passos 2–8 invertendo os papéis. Isso valida nos dois sentidos o GATT Server (CCCD `0x2902` + `notifyCharacteristicChanged` no Android 11 e `CBPeripheralManager` no iOS 27).

### Cenário C — Fallback óptico QR Code (`V1:...`)
No Delegado, copie a string `V1:...` exibida no cartão do recibo (ou teste sem conexão BLE ativa) e cole no campo **Fallback QR Code** da Mesa para confirmar a ingestão idêntica.

### Cenário D — Multi-hop (com um 3º celular)
Inicie o 1º celular como **Mesa**, o 2º como **Delegado / Relay** próximo à Mesa, e o 3º como **Delegado / Relay** fora do alcance da Mesa (próximo apenas ao 2º). Confira na aba **Malha & Logs** do 2º aparelho o contador `Relay > 0` enquanto o 3º recebe a cédula, vota e recebe `ACEITO`.

---

## 4. Execução automatizada E2E em hardware real (sem toque manual)

O script [run-e2e-hardware.py](run-e2e-hardware.py) dispara e valida os **Cenários A e B** automaticamente entre um iPhone pareado (via `xcrun devicectl` sem fio) e o Android 11 (via `adb` USB ou sem fio):

```bash
# Opcional: liberar ADB sem fio no Android 11 (com Wi-Fi ligado na mesma rede)
adb tcpip 5555
adb connect <IP_DO_ANDROID>:5555

# Roda Cenário A (iPhone=Mesa <-> Android=Delegado) e Cenário B (inverso)
python3 spike/ble/run-e2e-hardware.py
```

*(No iPhone, basta manter a tela desbloqueada durante a execução para que o `devicectl` possa lançar o app sem fio.)*
