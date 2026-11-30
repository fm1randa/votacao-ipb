# App iOS — Votação IPB (`ios/`)

Aplicativo nativo iOS/iPadOS do **Votação IPB** (`app.votacao.ipb`) em Swift 6
+ SwiftUI com suporte simultâneo às duas formas de conectividade sobre o mesmo
motor Go (`SQLite` WAL):

1. **Bluetooth (BLE Mesh — sem internet):** CoreBluetooth dual-role (Central +
   Peripheral) com criptografia ponta a ponta (Ed25519 + NaCl Box), relay
   multi-hop e contingência por QR Code.
2. **Rede local (Wi-Fi / Navegador / Telão):** a Mesa pode ativar o servidor
   HTTP/SSE (`internal/web`) na porta `:8090` sobre o mesmo banco SQLite da
   eleição ativa, liberando votação pelo navegador e projeção no **Telão**
   (`/screen`).

## Como compilar e testar

Pré-requisitos: macOS com Xcode, Go 1.24+ e `xcodegen` (`brew install xcodegen`).

```bash
# 1. Compila o motor Go como XCFramework (ios-arm64 + ios-arm64-simulator)
./ios/build-go.sh

# 2. Gera o projeto Xcode a partir do project.yml
cd ios && xcodegen generate

# 3. Roda os testes unitários no Simulador
xcodebuild test \
  -project VotacaoIPB.xcodeproj \
  -scheme VotacaoIPB \
  -destination 'platform=iOS Simulator,name=iPhone 17'
```

Para instalar num iPhone físico, abra `ios/VotacaoIPB.xcodeproj` no Xcode e
selecione sua equipe de assinatura (*Signing & Capabilities*), ou passe
`DEVELOPMENT_TEAM=<SEU_TEAM_ID> -allowProvisioningUpdates` na linha de comando.
