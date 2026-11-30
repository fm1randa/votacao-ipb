# Protocolo BLE Mesh — Votação Offline (`votacao-ipb`) — v1 (Proposta)

Especificação do transporte **Bluetooth Low Energy (BLE) Mesh** para o sistema
de votação por escrutínio secreto das Sociedades Internas da IPB, permitindo
que uma Eleição rode **100% offline usando apenas celulares (Android e iOS)**,
sem internet, sem roteador e sem notebook obrigatório.

> **Base normativa e invariantes preservados:** [SPEC.md](../SPEC.md),
> [GLOSSARY.md](../GLOSSARY.md), [ADR-0001](adr/0001-sem-placar-parcial-em-escrutinio-secreto.md)
> (sem placar parcial enquanto aberto), [ADR-0002](adr/0002-presenca-desacoplada-do-token.md)
> (Presença ≠ Token), [ADR-0003](adr/0003-token-de-4-caracteres.md) (Token de 4 caracteres)
> e [ADR-0013](adr/0013-sigilo-do-voto.md) (sigilo do Voto via `vote_key` com salt destruída no encerramento).
> Decisão arquitetural: [ADR-0016](adr/0016-votacao-offline-ble-mesh.md).

---

## 1. Objetivos e premissas de desenho

1. **Zero infraestrutura de rede:** qualquer pessoa leiga consegue operar a Mesa
   e votar usando apenas celulares Android e iOS, sem configurar Wi-Fi, IP ou
   roteador.
2. **Interoperabilidade estrita Android ↔ iOS:** usar exclusivamente primitivos
   suportados pelas duas plataformas em apps públicos de loja (BLE GATT +
   Advertising mínimo; sem Wi-Fi Direct e sem payloads arbitrários em
   Advertising, que o iOS bloqueia).
3. **Topologia assimétrica (Mesa como autoridade única):** diferente de um chat
   P2P genérico (como o BitChat), numa Eleição existe uma fonte única da
   verdade (a **Mesa**). A malha serve para levar o estado/cédula/recibos da
   Mesa aos votantes e os votos cifrados dos votantes à Mesa, sem precisar de
   consenso distribuído nem roteamento ponto-a-ponto complexo.
4. **Sigilo de ponta a ponta na malha:** celulares intermediários que repassam
   pacotes (*relays*) **nunca** têm acesso ao Token nem à escolha do Voto.
5. **Motor único em Go:** a lógica do protocolo (codec, criptografia,
   deduplicação, ingestão na Mesa) vive em Go puro (`internal/bleproto/`),
   alimentando diretamente o `*store.Store` ([internal/store/](../internal/store/))
   e coexistindo com o servidor Web/LAN (Telão e Relatório).
6. **Fallback óptico (QR Code):** o mesmo pacote de voto cifrado (~87 bytes)
   pode ser exibido como QR Code caso algum aparelho apresente falha no rádio
   Bluetooth.

---

## 2. Papéis e modelo criptográfico

### 2.1 Chaves da Mesa (por Eleição / sessão)

Ao iniciar uma sessão BLE para uma Eleição, a Mesa gera (e persiste enquanto a
sessão estiver ativa, ou renova ao reiniciar a sessão):

- **Par de assinatura `Ed25519`** (`sign_sk`, `sign_pk` — 32 bytes cada):
  assina todos os pacotes originados pela Mesa (`ANUNCIO_MESA`, `CEDULA`,
  `RECIBOS`, `RESULTADO`). Impede que um aparelho malicioso injete cédulas,
  resultados ou recibos falsos na malha.
- **Par de cifragem `X25519`** (`enc_sk`, `enc_pk` — 32 bytes cada):
  usado pelos votantes para selar `VOTO_ENVELOPE` e `VALIDAR_TOKEN` de ponta a
  ponta.
- **Identificador da Eleição (`election_id`, 4 bytes):**
  `trunc32(SHA-256(sign_pk || enc_pk))`. Isola o tráfego caso haja mais de uma
  eleição/teste no mesmo ambiente.
- **Código de conferência visual (`sas`, 4 dígitos):**
  `uint32_be(SHA-256("votacao-ipb-sas" || sign_pk || enc_pk)) % 10000`, exibido
  como `0000`–`9999` na Mesa e no Telão.

### 2.2 Estabelecimento de confiança (pareamento inicial)

O votante estabelece confiança nas chaves públicas da Mesa (`sign_pk`, `enc_pk`)
de uma de duas formas (uma única vez no início do Congresso/Plenária):

1. **QR Code da Eleição (caminho padrão):** a Mesa/Telão exibe um QR Code
   compacto com `votacao://ble/v1?p=<base64url(sign_pk || enc_pk)>` (~100
   caracteres). O delegado escaneia uma vez e o app fixa as chaves da Mesa.
2. **Descoberta automática + conferência visual (sem câmera):** o app descobre
   `ANUNCIO_MESA` via BLE, exibe o nome da entidade + o código de conferência
   `sas` de 4 dígitos, e o delegado confirma visualmente com a Mesa/Telão.

> **Sem MITM silencioso:** uma vez fixadas `sign_pk` e `enc_pk` para aquela
> Eleição, qualquer pacote da Mesa cuja assinatura Ed25519 não valide sob
> `sign_pk` é descartado imediatamente.

---

## 3. Camada de transporte BLE (Android ↔ iOS)

### 3.1 UUIDs GATT

| Elemento | UUID | Propriedades | Uso |
|---|---|---|---|
| **Service** | `1B0B0001-766F-7461-6361-6F2D69706231` | Primary Service | Identifica nós do `votacao-ipb` |
| **`CHAR_TX`** | `1B0B0002-766F-7461-6361-6F2D69706231` | `Write`, `Write Without Response` | Central envia frames para o Peripheral |
| **`CHAR_RX`** | `1B0B0003-766F-7461-6361-6F2D69706231` | `Notify` | Peripheral envia frames para o Central |

### 3.2 Advertising (descoberta compatível com iOS)

Como o `CBPeripheralManager` do iOS só aceita `CBAdvertisementDataServiceUUIDsKey`
e `CBAdvertisementDataLocalNameKey` em primeiro plano (rejeitando `Manufacturer
Data` e `Service Data`):

- **Service UUID:** `1B0B0001-766F-7461-6361-6F2D69706231`
- **Local Name (curto, ≤ 15 bytes):** `VP1-<election_id_hex>` (ex.: `VP1-9a3f10c2`)
  — permite filtrar nós da mesma Eleição antes mesmo de abrir conexão GATT.

### 3.3 Topologia de conexões e papel duplo

Cada aparelho atua simultaneamente como **Peripheral** e **Central** (suportado
em Android 8+ / API 26 e iOS 16+):

- **Orçamento de conexões por nó votante:** manter no máximo **2 a 4 conexões
  GATT simultâneas** (1–2 como Central + 1–2 como Peripheral), bem abaixo do
  limite típico dos controladores BLE (~5–7 conexões simultâneas).
- **Orçamento da Mesa:** até **4 a 6 conexões GATT diretas** com vizinhos
  próximos; os demais aparelhos se conectam aos vizinhos formando uma malha de
  2–4 saltos pelo salão.
- **Anti-duplicação de link:** ao descobrir um par já conectado no sentido
  oposto (usando o `node_ephemeral_id` trocado no `PEDIDO_SYNC`), o nó com menor
  ID encerra a conexão redundante.
- **Rotação suave:** se um nó não recebe tráfego novo de um vizinho por > 30s
  e há outros pares anunciando na vizinhança, pode rotacionar 1 slot de conexão
  para evitar ilhas isoladas (*partitions*).

### 3.4 Fragmentação no link GATT (Framing)

Negocia-se o maior MTU possível (`requestMtu(517)` no Android; automático no
iOS, tipicamente 185–512 bytes), com fallback seguro para MTU mínimo de 23 bytes
(20 bytes úteis por write/notify).

Cada frame GATT tem cabeçalho de **5 bytes**:

```
 0                   1                   2                   3
 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|  frame_flags  |          xfer_id (uint16 BE)  |  frag_idx hi  |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
|  frag_idx lo  |                 payload ...                   |
+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
```

- `frame_flags` (1B):
  - bit 0 (`0x01`): `FIRST` (primeiro fragmento da transferência)
  - bit 1 (`0x02`): `LAST` (último fragmento; mensagem de 1 frame leva `0x03`)
- `xfer_id` (uint16 big-endian): contador monotônico por conexão GATT.
- `frag_idx` (uint16 big-endian): índice do fragmento (`0, 1, 2, ...`).
- Limite máximo de pacote remontado: **32 KiB** (proteção contra exaustão de
  memória por par malicioso). Transferências incompletas expiram após **5 s**.

---

## 4. Formato dos pacotes e roteamento na malha

### 4.1 Cabeçalho comum (`PacketHeader`, 14 bytes, big-endian)

```
Offset  Tam  Campo        Descrição
------  ---  -----------  -------------------------------------------------
0       1    version      0x01
1       1    type         Tipo do pacote (§4.2)
2       1    ttl          Saltos restantes (padrão 5; 0 = não retransmitir)
3       1    flags        bit 0 (0x01) = payload comprimido com raw deflate
4       4    election_id  Prefixo SHA-256 das chaves da Mesa (4B)
8       6    packet_id    ID único para deduplicação no cache LRU
14      N    payload      Corpo específico do tipo
```

### 4.2 Tipos de pacote

| Código | Nome | Origem | Assinado / Cifrado | Comportamento na malha |
|---|---|---|---|---|
| `0x01` | `ANUNCIO_MESA` | Mesa | Assinado `Ed25519` | Substituível pelo `state_ver` mais alto; difundido (TTL 5) |
| `0x02` | `CEDULA` | Mesa | Assinado `Ed25519` (+ deflate) | Cacheada por `ballot_hash`; entregue sob demanda ou difusão |
| `0x03` | `VOTO_ENVELOPE` | Delegado | **Cifrado E2EE** (`X25519 + ChaCha20-Poly1305`) | Difundido até a Mesa (TTL 5) com store-and-forward curto |
| `0x04` | `RECIBOS` | Mesa | Assinado `Ed25519` (+ deflate opcional) | Substituível pelo `receipts_ver` mais alto; difundido (TTL 5) |
| `0x05` | `RESULTADO` | Mesa | Assinado `Ed25519` (+ deflate) | Publicado **só após encerrar** o escrutínio (ADR-0001) |
| `0x06` | `PEDIDO_SYNC` | Qualquer nó | Sem assinatura (`ttl=1`) | Apenas entre vizinhos diretos ao conectar/reconciliar |
| `0x07` | `VALIDAR_TOKEN` | Delegado | **Cifrado E2EE** (`X25519 + ChaCha20-Poly1305`) | Opcional: verifica token no Credenciamento antes do 1º escrutínio |
| `0x08` | `SOLICITACAO_ACESSO` | Delegado | **Cifrado E2EE** (`X25519 + ChaCha20-Poly1305`) | Difundido até a Mesa (TTL 5); retransmitido com o mesmo `pedido_nonce` ([ADR-0017](adr/0017-solicitacao-de-acesso-com-aprovacao-remota.md)) |
| `0x09` | `RESPOSTA_SOLICITACAO` | Mesa | Assinado `Ed25519`; Token **selado** para quem pediu | Difundido (TTL 5), indexado por `pedido_id`; `seq` novo a cada emissão |
| `0x0A` | `ROL` | Mesa | Assinado `Ed25519` (+ deflate) | Substituível pelo `rol_ver` mais alto; enviado ao conectar, no sync e quando muda |

### 4.3 Detalhamento dos payloads críticos

Todos os inteiros são **big-endian**; strings são **UTF-8** prefixadas por
`uint16` de comprimento (ou `uint8` quando indicado).

#### `0x01` — `ANUNCIO_MESA` (~180 bytes)
- `state_ver` (`uint32`): versão monotônica do estado da Eleição.
- `election_status` (`uint8`): `0=aguardando`, `1=escrutinio_aberto`,
  `2=escrutinio_encerrado`, `3=eleicao_encerrada`.
- `estado_flags` (`uint8`, antigo `abertura_declarada`): bit 0 (`0x01`) =
  Abertura declarada; bit 1 (`0x02`) = **recebimento de Solicitações de acesso
  aberto** (ADR-0017 — o votante sabe antes de tentar); bit 2 (`0x04`) = o
  pedido **fora do rol pede a unidade** (Âmbitos federados: unidade ou Nato;
  desligado no Âmbito local, onde basta o nome). Demais bits zerados.
  Com os bits 1 e 2 desligados o byte é idêntico ao bool anterior.
  Decodificadores **devem** ler o byte por máscara (`flags & 0x01`) e ignorar
  os bits reservados (3–7).

  > **Incompatibilidade com apps antigos (até v0.45):** o decodificador antigo
  > lia `abertura_declarada == 1` e rejeita bytes sobrando no fim do pacote, por
  > isso não havia como acrescentar um campo que ele ignorasse. Com o
  > recebimento de Solicitações aberto (o padrão) ou o pedido fora do rol
  > pedindo unidade, esses apps leem a Abertura como **não declarada**. Todos
  > os aparelhos da mesma malha precisam estar na mesma versão (a da Mesa ou
  > mais nova). O Kotlin e o Swift não decodificam o pacote: recebem o estado
  > já decodificado pelo motor Go (`abertura_declarada` no JSON da Session).
- `round_id` (`uint32`): `0` se nenhum escrutínio ativo.
- `escrutinio_num` (`uint8`): `1..3`.
- `votaram_count` (`uint16`): total depositado no escrutínio aberto (**apenas
  progresso**, nunca votos por candidato — ADR-0001).
- `presentes_count` (`uint16`): total de presentes (Livro de Presença).
- `ballot_hash` (`32B`): SHA-256 do payload canônico de `CEDULA` do `round_id`
  atual (ou zeros se não houver escrutínio).
- `receipts_ver` (`uint32`): versão monotônica do lote `RECIBOS`.
- `result_ver` (`uint32`): versão do último `RESULTADO` encerrado.
- `entidade_nome` (`uint8 len + UTF-8`) e `cargo_nome` (`uint8 len + UTF-8`).
- `sign_pk` (`32B`) + `enc_pk` (`32B`) — presentes para descoberta inicial;
  ignorados/rejeitados se divergirem das chaves já fixadas pelo votante.
- `sig_ed25519` (`64B`): assinatura sobre `domain || payload_sem_assinatura`,
  com domínio `"votacao-ipb-v1-anuncio"`.

#### `0x02` — `CEDULA` (~800–1200 bytes comprimido para 100 delegados)
- `round_id` (`uint32`)
- `cargo_nome` (`uint8 len + UTF-8`)
- `atribuicao_ref` (`uint8 len + UTF-8`, ex.: `"Específica UMP, Art. 28"`)
- `restrito` (`uint8` bool: `1` se Indicação ou 3º escrutínio top-2)
- `count` (`uint16`) + lista de votáveis: `{elector_id (uint32), nome (uint8 len + UTF-8), unidade (uint8 len + UTF-8)}`
- `sig_ed25519` (`64B`): assinatura sobre `domain || payload_sem_assinatura`
  (descomprimido) com domínio `"votacao-ipb-v1-cedula"`. O `ballot_hash`
  anunciado em `ANUNCIO_MESA` é o `SHA-256` do `payload_sem_assinatura`
  canônico descomprimido.

#### `0x03` — `VOTO_ENVELOPE` (87 bytes totais com cabeçalho!)
Estrutura externa (visível na malha):
- `round_id` (`uint32`, 4B)
- `ephemeral_pk` (`32B`): chave pública `X25519` gerada aleatoriamente **para
  este envio** (não reutilizar entre votos).
- `ciphertext` (`21B`) + `tag` (`16B` Poly1305) = `37B`.

Derivação da chave simétrica:
- `shared = X25519(ephemeral_sk, enc_pk_mesa)`
- `key = HKDF-SHA256(ikm=shared, salt=election_id || round_id, info="votacao-ipb-v1-voto", len=32)`
- `nonce = 12 bytes zero` (seguro porque `ephemeral_sk` é único por envelope;
  alternativamente derivado via HKDF)
- `AAD = "votacao-ipb-v1-voto" || election_id || round_id || ephemeral_pk`
- Cifra: `ChaCha20-Poly1305`

Plaintext (21 bytes fixos — tamanho constante impede inferência por comprimento):
- `token` (`4B` ASCII — alfabeto do [internal/store/store.go](../internal/store/store.go#L86))
- `kind` (`1B`: `1=candidato`, `2=branco`, `3=nulo`)
- `votee_id` (`uint32`, 4B; `0` para branco/nulo)
- `receipt_nonce` (`8B` aleatório CSPRNG gerado pelo votante)
- `reserved` (`4B` zeros)

> **Compatibilidade com Fallback QR Code:** o mesmo conjunto de 87 bytes
> (`PacketHeader + VOTO_ENVELOPE`) prefixado por `"V1:"` + base64url (~119
> caracteres) cabe num **QR Code pequeno (versão 5–6)**, escaneável em < 1
> segundo pelo celular da Mesa. O fluxo de decriptação e gravação na Mesa é
> **idêntico**.

#### `0x07` — `VALIDAR_TOKEN` (74 bytes totais)
Mesmo esquema E2EE de `VOTO_ENVELOPE` sem `round_id` no corpo externo
(`salt = election_id || uint32(0)`, `info/AAD = "votacao-ipb-v1-token"`),
plaintext de 12 bytes: `token (4B) || receipt_nonce (8B)`. Total:
`14 (header) + 32 (ephemeral_pk) + 12 (ciphertext) + 16 (tag) = 74 bytes`.
Permite ao delegado conferir o código recebido no Credenciamento antes mesmo do
1º escrutínio abrir.

#### `0x08` — `SOLICITACAO_ACESSO` (107 bytes totais no tipo 1)
Pedido de acesso do Delegado sem Token ([ADR-0017](adr/0017-solicitacao-de-acesso-com-aprovacao-remota.md)).
Mesmo esquema E2EE de `VALIDAR_TOKEN` (`salt = election_id || uint32(0)`,
`info/AAD = "votacao-ipb-v1-solicitacao"`), corpo externo
`ephemeral_pk (32B) || ciphertext || tag (16B)`. O primeiro byte do plaintext
é o `tipo`; outros valores são rejeitados.

Tipo `1` — nome do rol (plaintext de 45 bytes):
- `tipo` (`1B`) = `1`
- `elector_id` (`uint32`): nome escolhido no `ROL`
- `reply_pk` (`32B`): chave pública `X25519` gerada pelo aparelho que pede,
  para a Mesa selar o Token
- `pedido_nonce` (`8B` CSPRNG)

Tipo `2` — fora do rol (tamanho variável, 46 a 810 bytes de plaintext):
- `tipo` (`1B`) = `2`
- `reply_pk` (`32B`) e `pedido_nonce` (`8B`), como no tipo 1
- `flags` (`1B`): bit 0 = Nato; demais zerados (pacote com outro bit é rejeitado)
- `nome`, `unidade`, `nascimento` (cada um `uint8 len + UTF-8`): nome é
  obrigatório; `unidade` é a UMP Local (ou a unidade do Âmbito), vazia se Nato;
  `nascimento` é `AAAA-MM-DD` ou vazio.

As regras do Âmbito ficam na Mesa (as mesmas da Rede local): nos federados,
quem não é Nato precisa da unidade; no local só o nome vale. Fora delas a
resposta é `INVALIDA`. A Mesa pode corrigir os dados antes de aprovar; a
aprovação inclui a pessoa no rol (unidade existente ou criada) e a credencia
numa só Operação.

`pedido_id = trunc64(SHA-256("votacao-ipb-v1-pedido" || pedido_nonce))`.
Retransmissão: enquanto não houver resposta final, o app gera um envelope novo
(chave efêmera nova → novo `packet_id`) com o **mesmo** `pedido_nonce` e a mesma
`reply_pk` — a cada 4 s até a 1ª resposta e a cada 15 s enquanto `PENDENTE`. A
Mesa grava no banco da Eleição (tabela `solicitacao_ble`, fora dos retratos do
Histórico) `pedido_id → (Solicitação, reply_pk, Token selado)` na mesma
transação que cria a Solicitação e, num `pedido_id` já visto — inclusive depois
de um reinício do app — só reemite a resposta: nunca cria outra Solicitação.
Pedidos barrados (duplicada, fechada, encerrada, inválida) não criam vínculo.
A Solicitação entra na **mesma fila** do store que as da Rede local, com as
mesmas regras (uma por nome do rol, recebimento fechado e eleição encerrada
barram).

#### `0x09` — `RESPOSTA_SOLICITACAO` (77 ou 137 bytes de payload)
- `pedido_id` (`8B`)
- `seq` (`uint32`): cresce a cada emissão da Mesa, para que a mesma resposta
  reenviada atravesse o cache de deduplicação dos relays; o votante aplica só
  `seq` maior que o último visto.
- `status` (`1B`): `0 = PENDENTE`, `1 = APROVADA`, `2 = RECUSADA`,
  `3 = DUPLICADA` (nome já pedido/credenciado), `4 = FECHADA` (recebimento
  fechado), `5 = ENCERRADA` (Eleição encerrada), `6 = INVALIDA` (nome fora do
  rol / Solicitação sumiu num Restaurar).
- `token_selado` (`60B`, **só** se `APROVADA`):
  `ephemeral_pk (32B) || AEAD(pedido_id (8B) || token (4B)) (12B + 16B tag)`,
  selado para `reply_pk` com `salt = election_id || uint32(0)` e
  `info/AAD = "votacao-ipb-v1-resposta"`. Só o dono de `reply_sk` abre; o
  `pedido_id` dentro do plaintext amarra o Token ao pedido.
- `sig_ed25519` (`64B`) sobre `"votacao-ipb-v1-resposta" || payload_sem_assinatura`.

Na aprovação a Mesa resgata o Token do store e, na mesma transação, o apaga
de `solicitacao.token_entregue` e guarda **só a versão selada** em
`solicitacao_ble` — que a Mesa não abre (só `reply_sk`); a tela da Mesa nunca o
mostra. Assim um reinício do app entre a aprovação e a entrega não perde o
Token. Desfazer a aprovação volta a resposta a `PENDENTE` e descarta a versão
selada; uma nova aprovação sela o Token novo.

Status ao longo do tempo: `RECUSADA` quando a Mesa recusa (o aparelho pode
fazer um pedido novo, com outro `pedido_nonce`); uma pendente vira `ENCERRADA`
se a Eleição é encerrada e volta a `PENDENTE` se for reaberta. O votante aplica
qualquer resposta de `seq` maior, mesmo após um status final.

**Versões depois de reinício:** `state_ver`, `rol_ver` e o `seq` das respostas
partem de `época << 20`, onde `época` é um contador persistido no banco que
cresce a cada abertura do motor da Mesa. Como os relays só aceitam versão
maior, isso mantém a malha aceitando a Mesa reaberta.

#### `0x0A` — `ROL` (assinado, raw deflate)
Nomes do rol que ainda podem ser escolhidos numa Solicitação (não credenciados):
- `rol_ver` (`uint32`): cresce só quando o conteúdo muda (como `state_ver`)
- `count` (`uint16`) + `{elector_id (uint32), nome (uint8 len + UTF-8), unidade (uint8 len + UTF-8)}`
- `sig_ed25519` (`64B`) sobre `"votacao-ipb-v1-rol" || payload_sem_assinatura`
  (descomprimido).

Mesmo formato de entrada da `CEDULA`; 400 nomes cabem com folga no limite de
32 KiB (fragmentado no GATT como qualquer pacote). A Mesa envia o `ROL` ao
conectar um vizinho, em resposta a `PEDIDO_SYNC` e difunde de novo quando
`rol_ver` muda; relays guardam o de maior `rol_ver` e o repassam no sync.

#### `0x04` — `RECIBOS` (9 bytes por voto confirmado)
Difundido pela Mesa em broadcast (elimina roteamento reverso na malha):
- `round_id` (`uint32`, `0` para respostas de `VALIDAR_TOKEN`)
- `receipts_ver` (`uint32`)
- `count` (`uint16`)
- Entradas (`count × 9 bytes`):
  - `receipt_id` (`8B`): `trunc64(SHA-256("votacao-ipb-v1-recibo" || receipt_nonce))`
  - `status` (`1B`):
    - `0 = ACEITO`
    - `1 = TOKEN_INVALIDO`
    - `2 = JA_VOTOU`
    - `3 = ESCRUTINIO_FECHADO`
    - `4 = VOTADO_INVALIDO`
- `sig_ed25519` (`64B`)

#### `0x05` — `RESULTADO` (só após encerramento do escrutínio)
- `round_id` (`uint32`), `result_ver` (`uint32`), `cargo_nome`, `escrutinio_num`
- `presentes` (`uint16`), `depositados` (`uint16`), `limiar` (`uint16`),
  `brancos` (`uint16`), `nulos` (`uint16`), `abstencoes` (`uint16`)
- `eleito_id` (`uint32`, `0` se sem eleito), `desempate_idade` (`uint8` bool)
- Lista de apuração: `[{elector_id, nome, unidade, votos}]`
- `sig_ed25519` (`64B`)

#### `0x06` — `PEDIDO_SYNC` (`ttl=1`, 24 bytes)
Trocado assim que uma conexão GATT abre:
- `node_ephemeral_id` (`8B`, aleatório por sessão, para desempate de link duplo)
- `state_ver` (`uint32`)
- `ballot_hash_prefix` (`4B`)
- `receipts_ver` (`uint32`)
- `result_ver` (`uint32`)

Cada par compara os números e envia apenas os snapshots que tem mais novos +
eventuais `VOTO_ENVELOPE` pendentes no buffer de store-and-forward.

---

## 5. Regras de malha, retransmissão e confiabilidade

1. **Deduplicação:** cada nó mantém cache LRU dos últimos **1024 `packet_id`**
   (TTL em memória de 10 minutos). Pacote já visto é descartado sem retransmitir.
2. **Flooding controlado:** ao receber um pacote inédito com `ttl > 1` e
   `election_id` compatível:
   - Valida a estrutura básica (e assinatura Ed25519 para tipos `0x01/0x02/0x04/0x05/0x09/0x0A`,
     evitando propagar lixo ou pacotes forjados pela malha!).
   - Decrementa `ttl = ttl - 1`.
   - Aguarda *jitter* aleatório de **20–80 ms** e encaminha aos demais vizinhos
     conectados (exceto quem enviou).
3. **Retransmissão idempotente do voto:**
   - Enquanto não enxergar seu `receipt_id` em um pacote `RECIBOS` assinado pela
     Mesa, o app do delegado gera um **novo `VOTO_ENVELOPE`** com nova chave
     efêmera `X25519` (logo novo `packet_id`, para atravessar o cache de
     deduplicação dos relays) mantendo o **mesmo `receipt_nonce`**, a cada
     **4–8 segundos** (com backoff leve).
   - Na Mesa, durante o escrutínio aberto, um mapa **exclusivamente em RAM**
     `HMAC(ram_salt, token) -> receipt_id` (com `ram_salt` efêmera só em
     memória, nunca gravada no `.db`) garante idempotência: se o mesmo token
     reenvia com o **mesmo `receipt_nonce`**, a Mesa devolve `ACEITO` (sem
     duplicar voto); se chegar o mesmo token com **outro `receipt_nonce`**,
     devolve `JA_VOTOU`.
4. **Store-and-forward de votos:** cada nó votante guarda em RAM os últimos
   **64 `VOTO_ENVELOPE`** recebidos para o `round_id` atual (apenas enquanto o
   escrutínio está aberto) e entrega a novos vizinhos via `PEDIDO_SYNC`. Ao
   encerrar o escrutínio, o buffer é limpo.

---

## 6. Garantias de sigilo (alinhamento com ADR-0013)

| Vetor de ataque / risco | Mitigação no protocolo BLE |
|---|---|
| Vizinho / relay lendo votos na malha | `VOTO_ENVELOPE` é cifrado E2EE (`X25519 + ChaCha20-Poly1305`) com chave efêmera por voto; tamanho fixo (87B). |
| Correlação de recibo ↔ voto ou ↔ votante | `receipt_id = trunc64(SHA-256(receipt_nonce))` é gerado aleatoriamente pelo votante; não deriva do token nem do candidato. |
| Inspeção do `.db` da Mesa após encerramento | `internal/store` continua gravando `vote_key = HMAC(salt, token)` e anulando `vote_key_salt` ao encerrar (ADR-0013). |
| Memória da Mesa pós-encerramento | Ao encerrar o escrutínio, a Mesa **zera** o mapa em RAM `vote_key -> receipt_id` e a lista de recibos do escrutínio. |
| Cédula ou placar forjado por terceiro | `ANUNCIO_MESA`, `CEDULA`, `RECIBOS`, `RESULTADO`, `RESPOSTA_SOLICITACAO` e `ROL` exigem assinatura `Ed25519` da chave fixada no pareamento. |
| Relay lendo o Token entregue por Solicitação | O Token vai selado para a `reply_pk` de quem pediu; o pedido viaja E2EE para a Mesa. A Mesa resgata o Token do banco na aprovação e mantém só a versão selada, que ela mesma não abre (ADR-0017). |
| Vazamento de placar parcial | `ANUNCIO_MESA` carrega apenas `votaram_count` (progresso); `RESULTADO` só é assinado após encerrar (ADR-0001). |

---

## 7. Invariantes e casos de borda operacionais

- **Desfazer/Restaurar pelo Histórico (ADR-0006):** se a Mesa restaurar um
  estado anterior, `state_ver` **sempre incrementa** (nunca recua!), fazendo
  todos os nós na malha convergirem para o estado restaurado.
- **Reemissão de Token (ADR-0002):** o novo token é validado diretamente no
  `Store`; o comportamento é idêntico ao web/LAN.
- **Coexistência Web/LAN + BLE:** cada voto aceito via BLE chama
  `Store.CastVote(...)` e dispara `hub.Broadcast()`, mantendo o Telão web e a
  Mesa web atualizados em tempo real se houver rede local ativa.
- **iOS em segundo plano:** o protocolo não depende de background BLE contínuo
  — durante os minutos de votação o app fica em primeiro plano (tela acesa), e
  ao voltar de eventual suspensão o `PEDIDO_SYNC` reconcilia o estado em < 1 s.
