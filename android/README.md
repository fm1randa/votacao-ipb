# App Android — Votação IPB (`android/`)

Aplicativo nativo Android do **Votação IPB** (`app.votacao.ipb`) com suporte
simultâneo às duas formas de conectividade sobre o mesmo motor Go (`SQLite` WAL):

1. **Bluetooth (BLE Mesh — sem internet):** funciona 100% offline usando apenas
   os celulares, com criptografia ponta a ponta (Ed25519 + NaCl Box),
   retransmissão automática (multi-hop) e contingência por QR Code.
2. **Rede local (Wi-Fi / Navegador / Telão):** a Mesa pode ativar o servidor
   HTTP/SSE (`internal/web`) na porta `:8090` para liberar votos pelo navegador
   (para quem não instalou o app) e projetar o **Telão** (`/screen`) em tempo
   real, compartilhando o mesmo banco SQLite com os aparelhos Bluetooth.

## Como compilar

Pré-requisitos: Go 1.24+, Android SDK (`platforms/android-34`), Android NDK e
JDK 21.

```bash
# 1. Compila o motor Go (arm64-v8a + armeabi-v7a) em android/app/src/main/jniLibs/
./android/build-go.sh

# 2. Monta o APK de debug
cd android
./gradlew assembleDebug
```

O APK gerado fica em `android/app/build/outputs/apk/debug/app-debug.apk`.
Para instalar via USB:

```bash
adb install -r android/app/build/outputs/apk/debug/app-debug.apk
```

## Solicitação de acesso (ADR-0017)

- **Delegado:** "Não tenho Token" → busca no rol difundido pela Mesa ou
  "Não estou na lista" (igreja/nascimento/Nato só nos Âmbitos federados,
  conforme `anuncio.fora_do_rol_pede_unidade`) → "Aguardando a Mesa" → entra
  sozinho e vê o Token uma única vez. O pedido em andamento
  (`solicitacao.salva`) fica em `SharedPreferences` e é retomado com
  `voter_restaurar_solicitacao` ao reabrir o app — sem criar pedido novo.
- **Mesa:** fila na aba Credenciamento (Aprovar/Recusar um a um; fora do rol
  abre "Conferir e aprovar"), interruptor do recebimento, alertas de tentativa
  repetida e, em quem entrou por Solicitação, "Chegou?" → conflito →
  Reemitir Token.
- Pela Rede local o Delegado usa o navegador (`/delegado/solicitar`), que já
  tem o fluxo completo.
