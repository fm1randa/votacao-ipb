# Solicitação de acesso com aprovação remota da Mesa

> **Status: ACEITA** — decidida pelo mantenedor no grilling de 30/11/2026.

O Credenciamento pela Mesa (achar o nome, credenciar, ditar o Token) é o
gargalo de chegada relatado pelos usuários. Decidimos que o próprio Delegado (ou
Sócio Ativo) faz uma **Solicitação de acesso** pelo celular — Rede local e BLE
Mesh — e a Mesa a **aprova à distância, da fila, sem ver a pessoa**; o Token vai
direto ao celular de quem pediu e a Mesa nunca o vê. O cadastro prévio e o
Credenciamento manual continuam valendo. O recebimento de Solicitações vem
**ligado** por padrão e a Mesa pode fechá-lo.

## Considered Options

- **Conferência presencial** (a pessoa mostra a tela na Mesa antes da aprovação):
  fecharia o furo abaixo, mas devolve uma fila à Mesa. Rejeitada pela velocidade.
- **CPF no lugar do Token**: liga identidade ao voto e derruba o sigilo
  ([ADR-0013](0013-sigilo-do-voto.md)). Rejeitada.

## Consequences

A aprovação remota **enfraquece a trava do [ADR-0002](0002-presenca-desacoplada-do-token.md)**:
se alguém solicitar no nome de um Delegado ausente e for aprovado, Presença e
Token sobem juntos e a Reconciliação **não** detecta. Mitigações aceitas:

- **Uma Solicitação por nome do rol** — segunda Solicitação para o mesmo nome é
  barrada e alerta a Mesa.
- **Aprovação uma a uma**, sem "aprovar todas" nem aprovação automática.
- **Conflito na chegada da pessoa real**: a Mesa vê "credenciado por Solicitação
  às HH:MM" e **reemite** o Token. A Presença não sobe, então se o impostor votar,
  `depositados > presentes` volta a disparar o alarme — a detecção é restaurada a
  partir desse ponto, não antes.

Nos casos em que a pessoa real nunca aparece, o voto do impostor passa. É a
mesma aposta de ambiente fechado e de confiança do [ADR-0003](0003-token-de-4-caracteres.md);
se o contexto mudar, a conferência presencial é a revisão natural.
