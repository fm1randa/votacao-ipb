# Votação offline via BLE Mesh em apps nativos (Android + iOS) sobre motor Go único

> **Status: PROPOSTA (v2) — arquitetura fechada pelo mantenedor; aguarda spike físico.**
> Numeração: `0015` está reservada para o PR #17 (`feat/ios-casca-fina`).
> Plano e fases do spike: issue #21 (Plan 007).
> Especificação do protocolo: [docs/protocolo-ble.md](../protocolo-ble.md).

## Contexto — o teto físico do hotspot de celular

O uso real do sistema em eleições sem internet expôs o limite já suspeitado no
spike do app Android ([ADR-0011](0011-app-android-casca-fina.md)): o hotspot do
próprio celular (`LocalOnlyHotspot` / Acesso Pessoal) trava em **~5 conexões
simultâneas** por limitação de firmware/rádio do aparelho (não do servidor Go).

Embora um roteador de viagem externo resolva esse teto no modelo HTTP/Wi-Fi,
ele introduz **custo financeiro**, **um equipamento extra** e **configuração de
rede** — barreiras incompatíveis com o objetivo de que pessoas leigas conduzam
uma eleição 100% offline levando **apenas celulares** (sem internet, sem
roteador e sem notebook).

## Decisão

Adotar uma nova arquitetura de transporte **BLE Mesh** (inspirada no BitChat),
mantendo o **motor Go único** como fonte da verdade e coexistindo com o
servidor Web/LAN atual:

1. **Transporte BLE Mesh sobre GATT (Android ↔ iOS):**
   - BLE é o único rádio em que Android e iOS se comunicam offline sem
     roteador (Wi-Fi Direct não existe no iOS; Nearby Connections no iOS exige
     Wi-Fi; navegadores móveis bloqueiam Web Bluetooth no Safari/iOS).
   - Como o iOS proíbe payloads arbitrários em *BLE Advertising*, a descoberta
     usa `Service UUID + Local Name` curto e toda troca de dados ocorre via
     **GATT** (cada aparelho operando como Central + Peripheral simultâneos,
     mantendo 2–4 conexões com vizinhos e repassando pacotes em malha com TTL
     e deduplicação).
   - O protocolo completo — pacotes, fragmentação, criptografia E2EE
     (`X25519 + ChaCha20-Poly1305`), assinaturas da Mesa (`Ed25519`), difusão
     de recibos anônimos e fallback via QR Code — está especificado em
     [docs/protocolo-ble.md](../protocolo-ble.md).

2. **Apps nativos puros (Kotlin no Android + Swift no iOS):**
   - Cada plataforma implementa sua camada BLE nativa (Android BLE /
     CoreBluetooth) e interface nativa (Jetpack Compose / SwiftUI), seguindo a
     identidade visual da IPB ([ADR-0004](0004-identidade-visual-ipb.md)).
   - O mesmo app atende **Mesa** e **Delegado/Sócio** (e futuramente Telão),
     eliminando qualquer configuração de rede para o usuário leigo.

3. **Motor Go único servindo BLE e Web/LAN:**
   - As regras de domínio do GTSI, SQLite WAL, sigilo (`vote_key_salt`,
     [ADR-0013](0013-sigilo-do-voto.md)) e log de operações restaurável
     ([ADR-0006](0006-log-de-operacoes-restauravel.md)) permanecem centralizados
     em `internal/store/`.
   - Um novo pacote Go puro (`internal/bleproto/`) implementa o codec binário,
     criptografia, deduplicação e a máquina de estados da Mesa para ingestão de
     votos BLE, gerando também **vetores de teste** compartilhados entre Go,
     Kotlin e Swift.
   - No iOS, o motor Go integra-se in-process via `c-archive` / `.xcframework`
     (mesma abordagem validada na ADR-0015 / PR #17); no Android, via
     `c-shared` / JNI (ou ponte equivalente sem exigir reescrita das regras em
     Kotlin/Swift).
   - O servidor Web/LAN atual (`internal/web/`) **não é descartado**: continua
     operando sobre o mesmo `*store.Store`, atendendo Telão no projetor,
     Relatório imprimível e eleições com notebook/roteador. Votos recebidos via
     BLE gravam no mesmo banco e notificam o `hub` SSE ao vivo.

4. **Fallback óptico (QR Code criptografado):**
   - O envelope de voto (`VOTO_ENVELOPE`, 87 bytes) é autocontido e cifrado
     para a chave pública da Mesa. Se o Bluetooth de um celular falhar, o app
     exibe o mesmo envelope como QR Code para leitura pela câmera da Mesa, com
     sigilo e validação idênticos.

## Alternativas descartadas

- **Roteador de viagem / AP dedicado como único caminho:** resolve o limite de
  conexões sem mudar código, mas tem custo financeiro e exige levar e configurar
  hardware adicional — incompatível com o público leigo "só celulares". Continua
  como opção para quem já usa o modo Web/LAN.
- **Flutter ou Kotlin Multiplatform (KMP) para a UI:** reduziriam duplicação de
  telas, mas adicionam camada de ponte extra justamente sobre BLE (que ainda
  precisaria ser 100% nativo em Kotlin e Swift) e sobre o motor Go; o mantenedor
  optou por nativo puro (estilo BitChat) pelo controle direto das APIs de rádio
  e menor atrito com `CoreBluetooth` / Android BLE.
- **Modo Web puro / PWA sem app instalado:** impossível sobre BLE porque o
  Safari/iOS bloqueia Web Bluetooth; preso ao Wi-Fi.
- **Aposentar o servidor Web/LAN:** perderia o Telão em projetor, a impressão de
  Relatório/ata em notebook e a compatibilidade com eleições já estruturadas em
  LAN. Manter o motor Go único preserva ambos os mundos.
- **Google Nearby Connections / Wi-Fi Direct:** incompatíveis offline entre
  Android e iOS.

## Consequências e riscos aceitos

- **Instalação prévia obrigatória:** diferentemente do modelo Web/LAN (zero
  instalação nos eleitores), cada votante precisa instalar o app **antes** de
  ficar sem internet (Google Play / App Store). No Android é possível
  compartilhar o APK offline; no iOS, quem chegar sem o app depende de um
  aparelho reserva da organização (uso como urna compartilhada).
- **Custos de distribuição móvel:** publicar no iOS exige conta Apple Developer
  (US$ 99/ano) e revisão da App Store; Android exige conta Google Play (taxa
  única).
- **Complexidade de engenharia BLE:** stacks Bluetooth variam muito entre
  fabricantes Android (Xiaomi, Samsung, Motorola) e o iOS impõe restrições em
  segundo plano. Por isso, o protocolo será validado primeiro por um **spike
  físico** (Android ↔ iOS, multi-hop e estabilidade com 5–10 aparelhos) antes da
  construção da UI completa.
- **Superfície criptográfica:** erros em criptografia customizada comprometem o
  sigilo; o protocolo restringe-se estritamente a primitivas padronizadas
  (`Ed25519`, `X25519`, `HKDF-SHA256`, `ChaCha20-Poly1305`) da stdlib/x/crypto
  em Go e `CryptoKit` (iOS) / Tink ou BouncyCastle/Lazysodium (Android),
  validadas por vetores de teste cruzados.
- **Manutenção de duas UIs nativas:** telas e textos em português (termos do
  `GLOSSARY.md` por Âmbito e Sociedade) precisam ser mantidos em paridade entre
  Kotlin e Swift, mitigado mantendo toda a regra de negócio e presets no motor
  Go.
