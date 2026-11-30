# Votação de Diretoria (Sociedades Internas da IPB)

Contexto da eleição da Diretoria de uma Sociedade Interna da IPB — em qualquer
Âmbito (local, Federação, Confederação Sinodal ou Nacional) — por escrutínio
secreto e offline. A linguagem segue o GTSI (Guia de Trabalho das Sociedades
Internas da IPB).

## Language

**Âmbito**:
O nível da entidade cuja Diretoria se elege: Local, Federação, Confederação
Sinodal ou Confederação Nacional. Define quem vota (Sócio vs. Delegado), o
Evento (Plenária vs. Congresso), a base do Quórum e os Cargos.
_Avoid_: Nível, instância (use o termo único Âmbito).

**Sociedade Interna**:
Uma das cinco sociedades do GTSI: UMP, UPA, UPH, SAF ou UCP. Define os rótulos
dos Cargos (gênero: "Tesoureira" na SAF) e o nº de Vices da Nacional.
_Avoid_: Departamento, ministério.

**Congresso**:
A assembleia dos Âmbitos federados (Federação anual, Sinodal bienal, Nacional
quadrienal) onde se elege a Diretoria. No Âmbito local, o evento é a **Plenária**.
_Avoid_: Assembleia, sessão (são partes do Congresso, não o todo).

**Plenária**:
A reunião dos Sócios de uma sociedade local; a eleição ocorre em Plenária
extraordinária convocada para esse fim (Art. 90a). Equivalente local do Congresso.

**Federação**:
A união das sociedades locais de um Presbitério. Nos Congressos Sinodais, é a
unidade de representação.

**UMP Local**:
A sociedade de mocidade de uma igreja local. Base da representação para quórum
no Congresso da Federação.
_Avoid_: Sociedade (ambíguo — pode ser local ou interna em geral).

**Delegado**:
Pessoa com direito a voto num Congresso (Âmbitos federados), uma vez credenciada.
No Âmbito local não há Delegados — quem vota é o **Sócio Ativo**.
_Avoid_: Eleitor, sócio, votante, membro (todos mais amplos que Delegado).

**Sócio Ativo**:
Membro da igreja local arrolado na sociedade interna. Na Plenária local, só
Sócios Ativos presentes votam e são votados (Art. 6º § único, Art. 90b–c).
_Avoid_: Membro, comungante (o termo do GTSI é sócio ativo).

**Chamada**:
O equivalente local do Credenciamento: a Mesa marca o Sócio como presente e
entrega-lhe um Token (Art. 86 — vota quem respondeu à chamada). Sem credencial
e sem UMP de origem.

**Mesa**:
O grupo que dirige e opera o Congresso (e o sistema): credencia, abre/encerra
escrutínios e declara resultados.
_Avoid_: Administração, diretoria (a Diretoria é o que se elege, não quem opera).

**Credenciamento**:
O ato de marcar um Delegado como presente (Presença) e entregar-lhe um Token. No
GTSI: "Verificação de Poderes". Só existe nos Âmbitos federados; no local, o
equivalente é a **Chamada**.
_Avoid_: Check-in, login.

**Solicitação de acesso**:
O pedido que o próprio Delegado (ou Sócio Ativo, no Âmbito local) faz pelo
celular para ser credenciado: escolhe seu nome no rol ou, se não estiver nele,
informa nome, UMP Local, nascimento e se é Nato (declaração que a Mesa confere
ao aprovar). Não credencia nada sozinha — o Credenciamento (ou a
Chamada) só acontece quando a Mesa a **aprova**, e então o Token vai direto ao
celular de quem pediu, sem passar pela Mesa. Uma por nome do rol.
_Avoid_: Autocredenciamento, auto-cadastro (o Credenciamento é sempre ato da Mesa).

**Presença**:
O registro público de que um Delegado compareceu (equivale ao Livro de Presença).
Base do Quórum e da Reconciliação. Conta pessoas, não Tokens.

**Token**:
A credencial cega de votação entregue no Credenciamento. Identifica um Voto sem
identificar o Delegado que o emitiu. Um por Delegado, válido todo o Congresso.
**Não** serve para medir Presença.
_Avoid_: Senha, cédula (a cédula é o ato de votar; o Token é a chave anônima).

**Cargo**:
Um posto eletivo da Diretoria, eleito isoladamente. O preset vem do Âmbito +
Sociedade: Local sem Secretário Executivo, com redução expressa a
Presidente/Secretário/Tesoureiro (Art. 13); Federação/Sinodal completos
(Art. 26a); Nacional com Vice-presidentes regionais como cargos separados
(5; 6 na SAF — Art. 26b), sem validar a região do candidato. Sem o 2º
Secretário, o 1º exibe-se apenas como "Secretário".
_Avoid_: Eleição (a Eleição é do evento inteiro; um posto isolado é um Cargo).

**Escrutínio**:
Uma rodada de votação secreta para um único Cargo. Há até 3 por Cargo.
_Avoid_: Votação, turno (turno serve só para o 3º Escrutínio, o "segundo turno").

**Voto**:
A escolha secreta registrada num Escrutínio: um Delegado votado, ou Branco/Nulo.
Não guarda o Token, e sim um valor chaveado por Escrutínio (`vote_key = HMAC(salt,
token)`); a chave é destruída no encerramento, severando o elo Voto↔Token (ADR-0013).

**Branco**:
Voto de abstenção — o Delegado vota sem escolher ninguém. Conta no denominador.

**Nulo**:
Voto de rejeição/protesto — "nenhum dos nomes". Conta no denominador, reportado à
parte do Branco.

**Nato**:
Delegado que é membro por ofício (Diretoria atual e Secretários de Atividades) —
vota, mas não apresenta credencial e não representa uma unidade. Só existe nos
Âmbitos federados (Art. 52); na Plenária local todos são Sócios comuns.
_Avoid_: Ex-officio (use o termo do GTSI, "nato").

**Quórum**:
A presença mínima para o evento funcionar, computada pelo sistema conforme o
Âmbito: Local — mais da metade dos Sócios Ativos do rol; Federação — mais da
metade das UMPs Locais; Sinodal — mais da metade das Federações; Nacional —
mais da metade das Sinodais e ao menos 1/3 das Federações (Art. 12 §2º, 49).
Nos âmbitos federados conta unidades representadas, não pessoas — Natos não
somam ao denominador.

**Declaração de Abertura**:
O ato da Mesa que inicia a eleição (Art. 56c). Só habilita com Quórum computado
atingido E com presentes elegíveis em número ≥ Cargos a eleger (cada Cargo
exige uma pessoa distinta). Depois dela, Escrutínios abrem sem nova exigência
(a contagem segue visível). Não há override — rol incorreto corrige-se
editando o rol.

**Indicação**:
Nome proposto pelo Plenário para um Cargo (opcional). Sem Indicação, qualquer
Delegado credenciado pode receber Votos. A Indicação é do **Cargo**, não de um
Escrutínio: vale do 1º ao 2º Escrutínio (o 3º estreita aos dois mais votados —
Art. 91d–e) e não muda depois de aberta a votação (corrige-se desfazendo). Só
prevista nos Âmbitos federados; o Art. 90 não a contempla na Plenária local.
_Avoid_: Candidatura, chapa (não há chapas; a unidade é o Cargo).

**Operação**:
Uma ação da Mesa que muda o estado (credenciar, abrir/encerrar Escrutínio,
reiniciar/encerrar a Eleição). Registrada no Histórico com um retrato do estado
anterior. Votos não são Operações.

**Histórico**:
O log append-only de Operações. Permite **Desfazer** a última e **Restaurar** para
qualquer ponto anterior. Inspirado no log de operações do jj.

**Reiniciar a eleição**:
Operação que apaga Escrutínios e Votos e zera Presença/credenciamento, mantendo o
rol, os Cargos e os Tokens. Volta ao "pronto pra começar". Restaurável.
_Avoid_: Resetar (Resetar apaga TUDO da Eleição; Reiniciar preserva rol e Cargos).

**Eleição**:
O evento eleitoral completo de um Congresso ou Plenária — do cadastro à
proclamação. É a unidade que o Gerenciador lista, abre, reseta ou exclui.
Uma Eleição por vez fica **ativa** (é a que a Mesa e os votantes veem).

**Gerenciador de Eleições**:
A tela da Mesa que lista todas as Eleições, permite criar uma nova, abrir
(tornar ativa), Resetar ou Excluir. Trocar a Eleição ativa não derruba o
servidor.

**Resetar a Eleição**:
Operação que esvazia a Eleição por completo — rol, Cargos, Tokens, Votos,
configuração — e volta ao assistente de configuração. Mantém o Histórico e o
PIN. Restaurável (grava o retrato anterior). Exige digitar o nome exato.
_Avoid_: Reiniciar (que preserva rol e Cargos), limpar.

**Excluir a Eleição**:
Remove a Eleição definitivamente, inclusive seu Histórico. Irreversível —
não há Desfazer. Exige digitar o nome exato.

**Apuração**:
A contagem dos Votos de um Escrutínio e a aplicação da regra de maioria.

**Reconciliação**:
A conferência de que os Votos depositados não excedem os presentes, com o detalhe
de brancos, nulos e abstenções.

## Relationships

- Um **Congresso** elege vários **Cargos**, um de cada vez (cargo por cargo).
- Um **Cargo** é decidido por um a três **Escrutínios** (o 3º entre os dois mais votados).
- Um **Delegado** recebe um **Token** no **Credenciamento** e emite um **Voto** por **Escrutínio**.
- Um **Voto** referencia o **Delegado votado** (público), nunca o votante (sigilo).
- O **Quórum** mede-se por unidades representadas conforme o **Âmbito**: Sócios
  Ativos (Local), UMPs Locais (Federação), Federações (Sinodal), Sinodais +
  Federações (Nacional).

## Example dialogue

> **Dev:** "Quando abre o **Escrutínio** do Presidente, quem pode receber **Voto**?"
> **Mesa:** "Qualquer **Delegado** credenciado — salvo se o Plenário fez **Indicação**,
> aí só os indicados. No 3º **Escrutínio**, só os dois mais votados."
> **Dev:** "E o **Token** do **Delegado** vale só nesse **Escrutínio**?"
> **Mesa:** "O **Token** é um só pro **Congresso** todo; ele queima a cada **Escrutínio**
> em que vota, mas serve para todos os **Cargos**."

## Flagged ambiguities

- "Eleição" foi usada para um Cargo isolado — resolvido: um posto é um **Cargo**; a
  Eleição é do Congresso inteiro.
- "Eleitor"/"sócio" usados para quem vota — resolvido: no Congresso, quem vota é o
  **Delegado** credenciado.
