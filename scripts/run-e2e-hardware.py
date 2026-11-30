#!/usr/bin/env python3
"""
Orquestrador E2E físico sem toque manual para o Spike BLE Mesh (Fase 2):
- iPhone (wireless via `xcrun devicectl device process launch --console`)
- Android 11 (via `adb` USB ou wireless `adb connect <ip>:5555`)

Executa automaticamente:
  - Cenário A: iPhone como Mesa <-> Android 11 como Delegado
  - Cenário B: Android 11 como Mesa <-> iPhone como Delegado

Em ambos os sentidos valida (suíte `spike`):
  1. Autoteste `vectors_v1.json` (8 checks) nos dois aparelhos
  2. Descoberta BLE + conferência do SAS de 4 dígitos
  3. Entrega fragmentada da CEDULA (20 votáveis, ~1 KB via GATT)
  4. Voto cifrado E2EE (87B) -> recibo ACEITO (< 5000 ms)
  5. Voto duplicado com mesmo token -> recibo JA_VOTOU
  6. Encerramento do escrutínio -> segredos RAM zerados (ADR-0013) + RESULTADO assinado

E a Solicitação de acesso pelo BLE Mesh (suíte `sol`, ADR-0017), com o Delegado
sem Token e a Mesa decidindo pelas mesmas ações das telas nativas:
  1. Nome do rol -> pendente na Mesa -> aprovada -> Token selado -> voto ACEITO
  2. Segundo pedido para o mesmo nome -> DUPLICADA (alerta na Mesa)
  3. Pedido fora do rol -> Mesa recusa -> RECUSADA -> pede de novo -> aprovada
  4. Mesa fecha o recebimento -> pedido novo -> FECHADA
A ordem executada no aparelho é 3, 1, 2, 4 (fases 1..6 da automação dos apps):
com um Token já guardado a tela nativa do Delegado passa para a votação, então
a recusa e a espera só aparecem na tela (e nos screenshots) antes do primeiro
Token. O rol difundido só traz quem ainda não foi credenciado, então o pedido
duplicado (passo 2) disputa um nome ainda pendente: o Delegado pede
SOL_NOME_DUPLICADA e, com ele pendente, pede de novo com chave nova — para a
Mesa é outro aparelho.

Com `--evidencias <pasta>` grava os logs brutos, os eventos (JSONL), os
screenshots dos dois aparelhos e um resumo JSON.
"""

import argparse
import datetime
import json
import os
import queue
import subprocess
import sys
import tempfile
import threading
import time

BUNDLE_ID = "app.votacao.ipb"
ANDROID_PKG = "app.votacao.ipb"
ANDROID_ACT = "app.votacao.ipb/.MainActivity"
VECTORS_CHECKS = 8

# Iguais às constantes de automação dos apps (BleMeshManager.kt / BleMeshController.swift).
SOL_NOME_ROL = "Zeca Novo E2E"
SOL_NOME_DUPLICADA = "Teo Disputado E2E"
SOL_NOME_FECHADA = "Ana Tardia E2E"
SOL_FORA_NOME = "Visitante Fora do Rol"


def find_ios_device() -> str:
    with tempfile.NamedTemporaryFile(suffix=".json", delete=False) as tf:
        path = tf.name
    try:
        subprocess.run(
            ["xcrun", "devicectl", "list", "devices", "--json-output", path],
            check=True,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        with open(path, "r", encoding="utf-8") as f:
            data = json.load(f)
        for dev in data.get("result", {}).get("devices", []):
            hw = dev.get("hardwareProperties", {})
            conn = dev.get("connectionProperties", {})
            if hw.get("reality") == "physical" and hw.get("platform") == "iOS":
                if conn.get("pairingState") == "paired":
                    return hw.get("udid") or dev.get("identifier")
    finally:
        if os.path.exists(path):
            os.unlink(path)
    raise RuntimeError("Nenhum iPhone físico pareado encontrado em `xcrun devicectl list devices`.")


def find_android_device() -> str:
    out = subprocess.check_output(["adb", "devices"], text=True)
    for line in out.splitlines()[1:]:
        parts = line.strip().split()
        if len(parts) >= 2 and parts[1] == "device":
            return parts[0]
    raise RuntimeError("Nenhum aparelho Android encontrado em `adb devices`.")


def parse_spike_event(line: str):
    marker = "SPIKE_EVENT "
    idx = line.find(marker)
    if idx < 0:
        return None
    raw = line[idx + len(marker) :].strip()
    try:
        return json.loads(raw)
    except json.JSONDecodeError:
        return None


def reader_thread(proc: subprocess.Popen, source: str, out_q: queue.Queue, raw_log=None):
    assert proc.stdout is not None
    for line in proc.stdout:
        if raw_log is not None:
            try:
                raw_log.write(line)
                raw_log.flush()
            except ValueError:
                pass
        ev = parse_spike_event(line)
        if ev is not None:
            out_q.put((source, ev))
        elif "Error" in line or "error:" in line or "FBSOpenApplicationErrorDomain" in line:
            out_q.put((source, {"event": "RAW_ERROR", "line": line.strip()}))


def launch_ios(udid: str, env_vars: dict) -> subprocess.Popen:
    cmd = [
        "xcrun",
        "devicectl",
        "device",
        "process",
        "launch",
        "--device",
        udid,
        "--terminate-existing",
        "--console",
        "-e",
        json.dumps(env_vars),
        BUNDLE_ID,
    ]
    return subprocess.Popen(
        cmd,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        bufsize=1,
    )


def stop_android(serial: str):
    subprocess.run(["adb", "-s", serial, "shell", "am", "force-stop", ANDROID_PKG], check=False)


def start_android_logcat(serial: str, full: bool = False) -> subprocess.Popen:
    subprocess.run(["adb", "-s", serial, "logcat", "-c"], check=False)
    filtro = ["SPIKE_EVENT:I", "VotacaoBleSpike:V", "AndroidRuntime:E", "*:S"] if full else ["-s", "SPIKE_EVENT:I"]
    return subprocess.Popen(
        ["adb", "-s", serial, "logcat", "-v", "time"] + filtro,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        bufsize=1,
    )


def launch_android(serial: str, extras: list[str]):
    # Garante tela acesa no Android 11 para o BluetoothLeScanner rodar em foreground.
    subprocess.run(["adb", "-s", serial, "shell", "input", "keyevent", "KEYCODE_WAKEUP"], check=False)
    cmd = ["adb", "-s", serial, "shell", "am", "start", "-n", ANDROID_ACT] + extras
    subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL)


def terminate_proc(proc: subprocess.Popen | None):
    if proc is None:
        return
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=3)
        except subprocess.TimeoutExpired:
            proc.kill()


def run_scenario(name: str, board_side: str, ios_udid: str, android_serial: str, timeout_s: float) -> dict:
    voter_side = "android" if board_side == "ios" else "ios"
    print(f"\n=== {name} (Mesa={board_side.upper()} <-> Delegado={voter_side.upper()}) ===", flush=True)

    stop_android(android_serial)
    time.sleep(0.5)

    ev_q: queue.Queue = queue.Queue()
    ios_proc = None
    logcat_proc = start_android_logcat(android_serial)
    threading.Thread(target=reader_thread, args=(logcat_proc, "android", ev_q), daemon=True).start()

    events: dict[str, dict] = {}
    raw_errors: list[str] = []
    voter_started = False

    try:
        # 1) Inicia a Mesa primeiro
        if board_side == "ios":
            ios_proc = launch_ios(
                ios_udid,
                {"SPIKE_AUTO_MODE": "board", "SPIKE_AUTO_CLOSE_AFTER": "1"},
            )
            threading.Thread(target=reader_thread, args=(ios_proc, "ios", ev_q), daemon=True).start()
        else:
            launch_android(
                android_serial,
                ["--es", "auto_mode", "board", "--ei", "auto_close_after", "1"],
            )

        deadline = time.monotonic() + timeout_s
        while time.monotonic() < deadline:
            try:
                src, ev = ev_q.get(timeout=0.5)
            except queue.Empty:
                continue

            etype = ev.get("event", "")
            if etype == "RAW_ERROR":
                raw_errors.append(f"[{src}] {ev.get('line', '')}")
                print(f"  ! [{src}] {ev.get('line', '')}", flush=True)
                continue

            key = f"{src}:{etype}"
            if etype == "RECEIPT":
                key = f"{src}:RECEIPT:{ev.get('phase', '')}"
            events[key] = ev
            print(f"  -> {key}: {json.dumps(ev, ensure_ascii=False)}", flush=True)

            # 2) Assim que a Mesa estiver pronta, inicia o Delegado com SAS + token real
            if not voter_started and f"{board_side}:BOARD_READY" in events:
                board_ev = events[f"{board_side}:BOARD_READY"]
                sas = board_ev["sas"]
                tok = board_ev["tokens"][0]
                voter_started = True
                if voter_side == "android":
                    launch_android(
                        android_serial,
                        [
                            "--es", "auto_mode", "voter",
                            "--es", "auto_sas", sas,
                            "--es", "auto_token", tok,
                            "--ez", "auto_dup_test", "true",
                        ],
                    )
                else:
                    ios_proc = launch_ios(
                        ios_udid,
                        {
                            "SPIKE_AUTO_MODE": "voter",
                            "SPIKE_AUTO_SAS": sas,
                            "SPIKE_AUTO_TOKEN": tok,
                            "SPIKE_AUTO_DUP_TEST": "1",
                        },
                    )
                    threading.Thread(target=reader_thread, args=(ios_proc, "ios", ev_q), daemon=True).start()

            # 3) Condição de conclusão completa do cenário
            required = [
                f"{board_side}:VECTORS",
                f"{voter_side}:VECTORS",
                f"{board_side}:BOARD_READY",
                f"{voter_side}:DISCOVERED",
                f"{voter_side}:CEDULA_RECEIVED",
                f"{voter_side}:RECEIPT:first",
                f"{voter_side}:RECEIPT:dup",
                f"{board_side}:ROUND_CLOSED",
                f"{voter_side}:RESULTADO_RECEIVED",
            ]
            if all(k in events for k in required):
                break
    finally:
        terminate_proc(ios_proc)
        terminate_proc(logcat_proc)
        stop_android(android_serial)

    # Validações estritas
    failures = []
    for side in (board_side, voter_side):
        v = events.get(f"{side}:VECTORS")
        if not v or not v.get("ok") or v.get("checks_count") != VECTORS_CHECKS:
            failures.append(f"{side}:VECTORS falhou (esperava {VECTORS_CHECKS} checks: {v})")

    b_ready = events.get(f"{board_side}:BOARD_READY")
    v_disc = events.get(f"{voter_side}:DISCOVERED")
    if not b_ready or b_ready.get("cedula_count") != 20:
        failures.append(f"BOARD_READY inválido ({b_ready})")
    if not v_disc or not b_ready or v_disc.get("sas") != b_ready.get("sas"):
        failures.append(f"DISCOVERED/SAS divergente ({v_disc} vs {b_ready})")

    v_ced = events.get(f"{voter_side}:CEDULA_RECEIVED")
    if not v_ced or v_ced.get("votaveis_count") != 20:
        failures.append(f"CEDULA_RECEIVED incompleta ({v_ced})")

    r1 = events.get(f"{voter_side}:RECEIPT:first")
    if not r1 or r1.get("status") != "ACEITO" or r1.get("latency_ms", 999999) >= 5000:
        failures.append(f"RECEIPT(first) falhou ({r1})")

    r2 = events.get(f"{voter_side}:RECEIPT:dup")
    if not r2 or r2.get("status") != "JA_VOTOU":
        failures.append(f"RECEIPT(dup) esperado JA_VOTOU ({r2})")

    r_closed = events.get(f"{board_side}:ROUND_CLOSED")
    if not r_closed or r_closed.get("has_round_secrets") is not False:
        failures.append(f"ROUND_CLOSED / ADR-0013 falhou ({r_closed})")

    v_res = events.get(f"{voter_side}:RESULTADO_RECEIVED")
    if not v_res or v_res.get("depositados") != 1:
        failures.append(f"RESULTADO_RECEIVED falhou ({v_res})")

    return {
        "name": name,
        "ok": len(failures) == 0,
        "failures": failures,
        "raw_errors": raw_errors,
        "sas": b_ready.get("sas") if b_ready else "-",
        "latency_ms": r1.get("latency_ms") if r1 else None,
        "dup_latency_ms": r2.get("latency_ms") if r2 else None,
        "peers": (r1 or v_ced or {}).get("peers", []),
        "voter_frames_rx": (v_res or v_ced or {}).get("frames_rx"),
        "board_frames_tx": (r_closed or {}).get("frames_tx"),
    }


def take_screenshot(side: str, ios_udid: str, android_serial: str, path: str) -> str:
    """Captura a tela do aparelho; devolve "" ou a mensagem de erro."""
    try:
        if side == "android":
            with open(path, "wb") as f:
                subprocess.run(
                    ["adb", "-s", android_serial, "exec-out", "screencap", "-p"],
                    check=True, stdout=f, stderr=subprocess.PIPE, timeout=20,
                )
        else:
            subprocess.run(
                ["pymobiledevice3", "developer", "dvt", "screenshot", "--udid", ios_udid, path],
                check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=60,
            )
        return ""
    except FileNotFoundError as e:
        return f"ferramenta ausente: {e}"
    except subprocess.CalledProcessError as e:
        return (e.stderr or b"").decode(errors="replace").strip()[-300:] or str(e)
    except subprocess.TimeoutExpired:
        return "timeout"


class Screens:
    """Screenshots em threads, para não travar o laço de eventos."""

    def __init__(self, out_dir: str | None, ios_udid: str, android_serial: str):
        self.out_dir = out_dir
        self.ios_udid = ios_udid
        self.android_serial = android_serial
        self.done: dict[str, str] = {}
        self.threads: list[threading.Thread] = []
        self.lock = threading.Lock()

    def shoot(self, side: str, name: str, delay: float = 0.0):
        if not self.out_dir or name in self.done:
            return
        path = os.path.join(self.out_dir, f"{name}-{side}.png")
        self.done[name] = "pendente"

        def run():
            if delay:
                time.sleep(delay)
            err = take_screenshot(side, self.ios_udid, self.android_serial, path)
            with self.lock:
                self.done[name] = path if not err else f"FALHOU: {err}"
            print(f"  [screenshot] {name}-{side}: {self.done[name]}", flush=True)

        t = threading.Thread(target=run, daemon=True)
        t.start()
        self.threads.append(t)

    def wait(self):
        for t in self.threads:
            t.join(timeout=70)


def run_sol_scenario(
    name: str, board_side: str, ios_udid: str, android_serial: str, timeout_s: float, ev_dir: str | None
) -> dict:
    """Solicitação de acesso pelo BLE Mesh entre os dois aparelhos (ADR-0017)."""
    voter_side = "android" if board_side == "ios" else "ios"
    print(f"\n=== {name} · Solicitação de acesso (Mesa={board_side.upper()} <-> Delegado={voter_side.upper()}) ===", flush=True)

    out_dir = None
    raw_logs = {}
    if ev_dir:
        out_dir = os.path.join(ev_dir, f"{name.replace(' ', '-').lower()}-sol")
        os.makedirs(out_dir, exist_ok=True)
        raw_logs = {
            "android": open(os.path.join(out_dir, "android-logcat.log"), "w", encoding="utf-8"),
            "ios": open(os.path.join(out_dir, "ios-console.log"), "w", encoding="utf-8"),
        }
    events_log = open(os.path.join(out_dir, "eventos.jsonl"), "w", encoding="utf-8") if out_dir else None
    screens = Screens(out_dir, ios_udid, android_serial)

    stop_android(android_serial)
    time.sleep(0.5)

    ev_q: queue.Queue = queue.Queue()
    ios_procs: list[subprocess.Popen] = []
    logcat_proc = start_android_logcat(android_serial, full=True)
    threading.Thread(
        target=reader_thread, args=(logcat_proc, "android", ev_q, raw_logs.get("android")), daemon=True
    ).start()

    def start_ios(env: dict):
        p = launch_ios(ios_udid, env)
        ios_procs.append(p)
        threading.Thread(target=reader_thread, args=(p, "ios", ev_q, raw_logs.get("ios")), daemon=True).start()

    timeline: list[tuple[float, str, dict]] = []
    raw_errors: list[str] = []
    voter_started = False
    t0 = time.monotonic()

    try:
        if board_side == "ios":
            start_ios({"SPIKE_AUTO_MODE": "board", "SPIKE_AUTO_SOL": "1"})
        else:
            launch_android(android_serial, ["--es", "auto_mode", "board", "--ez", "auto_sol", "true"])

        deadline = t0 + timeout_s
        while time.monotonic() < deadline:
            try:
                src, ev = ev_q.get(timeout=0.5)
            except queue.Empty:
                continue
            t = round(time.monotonic() - t0, 2)
            etype = ev.get("event", "")
            if etype == "RAW_ERROR":
                raw_errors.append(f"[{src}] {ev.get('line', '')}")
                print(f"  ! [{src}] {ev.get('line', '')}", flush=True)
                continue
            timeline.append((t, src, ev))
            if events_log:
                events_log.write(json.dumps({"t": t, "src": src, **ev}, ensure_ascii=False) + "\n")
                events_log.flush()
            print(f"  {t:7.2f}s [{src}] {etype}: {json.dumps(ev, ensure_ascii=False)}", flush=True)

            if src == board_side and etype == "BOARD_READY" and not voter_started:
                voter_started = True
                sas = ev["sas"]
                if voter_side == "android":
                    launch_android(
                        android_serial,
                        ["--es", "auto_mode", "voter", "--es", "auto_sas", sas, "--ez", "auto_sol", "true"],
                    )
                else:
                    start_ios({"SPIKE_AUTO_MODE": "voter", "SPIKE_AUTO_SAS": sas, "SPIKE_AUTO_SOL": "1"})

            # Screenshots das telas nativas.
            if src == voter_side and etype == "SOL_STATUS":
                fase, st = ev.get("fase"), ev.get("status")
                if fase == 1 and st == "pendente":
                    screens.shoot(voter_side, "delegado-1-aguardando-mesa", 0.8)
                elif fase == 1 and st == "recusada":
                    screens.shoot(voter_side, "delegado-2-recusada", 0.8)
                elif fase == 2 and st == "pendente":
                    screens.shoot(voter_side, "delegado-3-aguardando-de-novo", 0.8)
                elif fase == 2 and st == "aprovada":
                    screens.shoot(voter_side, "delegado-4-aprovada-token", 1.2)
                elif fase == 5 and st == "duplicada":
                    screens.shoot(voter_side, "delegado-6-duplicada", 0.8)
                elif fase == 6 and st not in ("enviando",):
                    screens.shoot(voter_side, f"delegado-7-fase6-{st}", 0.8)
            if src == voter_side and etype == "RECEIPT" and ev.get("phase") == "sol3":
                screens.shoot(voter_side, "delegado-5-voto-aceito", 0.8)
            if src == board_side and etype == "SOL_MESA_PENDENTE" and ev.get("nome") == SOL_NOME_ROL:
                screens.shoot(board_side, "mesa-1-fila-pendente", 0.8)
            if src == board_side and etype == "SOL_MESA_RECEBIMENTO_FECHADO":
                screens.shoot(board_side, "mesa-2-recebimento-fechado", 1.0)

            if src == voter_side and etype == "SOL_FIM":
                time.sleep(2.0)
                break
    finally:
        screens.wait()
        for p in ios_procs:
            terminate_proc(p)
        terminate_proc(logcat_proc)
        stop_android(android_serial)
        if events_log:
            events_log.close()
        for f in raw_logs.values():
            f.close()

    def find(side: str, etype: str, **kw):
        for t, src, ev in timeline:
            if src == side and ev.get("event") == etype and all(ev.get(k) == v for k, v in kw.items()):
                return t, ev
        return None, None

    def status_final(fase: int):
        last = (None, None)
        for t, src, ev in timeline:
            if src == voter_side and ev.get("event") == "SOL_STATUS" and ev.get("fase") == fase:
                last = (t, ev)
        return last

    def dur(a, b):
        return round(b - a, 2) if a is not None and b is not None else None

    steps = []

    def step(label: str, checks: list[tuple[bool, str]], t_ini, t_fim):
        falhas = [msg for ok, msg in checks if not ok]
        steps.append({
            "passo": label,
            "ok": not falhas,
            "falhas": falhas,
            "inicio_s": t_ini,
            "fim_s": t_fim,
            "duracao_s": dur(t_ini, t_fim),
        })

    vb = find(board_side, "VECTORS")[1] or {}
    vv = find(voter_side, "VECTORS")[1] or {}
    step("0. Autoteste vetores (8 checks) nos dois aparelhos", [
        (vb.get("ok") is True and vb.get("checks_count") == VECTORS_CHECKS, f"Mesa: {vb}"),
        (vv.get("ok") is True and vv.get("checks_count") == VECTORS_CHECKS, f"Delegado: {vv}"),
    ], None, None)

    # Passo 1 (fase 3 no aparelho): nome do rol -> aprovada -> Token -> voto ACEITO.
    t_p3, _ = find(voter_side, "SOL_PEDIDO_ENVIADO", fase=3, ok=True)
    t_pend3, _ = find(voter_side, "SOL_STATUS", fase=3, status="pendente")
    t_mesa3, _ = find(board_side, "SOL_MESA_PENDENTE", nome=SOL_NOME_ROL)
    t_dec3, dec3 = find(board_side, "SOL_MESA_DECIDIU", nome=SOL_NOME_ROL, acao="aprovada")
    t_apr3, apr3 = find(voter_side, "SOL_STATUS", fase=3, status="aprovada")
    t_rec3, rec3 = find(voter_side, "RECEIPT", phase="sol3")
    step("1. Rol -> pendente na Mesa -> aprovada -> Token selado -> voto ACEITO", [
        (t_p3 is not None, "pedido pelo rol não saiu"),
        (t_pend3 is not None, "Delegado não viu 'pendente'"),
        (t_mesa3 is not None, "Mesa não viu o pedido na fila"),
        (bool(dec3 and dec3.get("ok")), f"Mesa não aprovou ({dec3})"),
        (bool(apr3 and apr3.get("token_len") == 4), f"Token não chegou ao Delegado ({apr3})"),
        (bool(rec3 and rec3.get("status") == "ACEITO"), f"recibo do voto ({rec3})"),
    ], t_p3, t_rec3)

    t_p4, _ = find(voter_side, "SOL_PEDIDO_ENVIADO", fase=4, ok=True)
    t_pend4, _ = find(voter_side, "SOL_STATUS", fase=4, status="pendente")
    t_mesa4, _ = find(board_side, "SOL_MESA_PENDENTE", nome=SOL_NOME_DUPLICADA)
    t_p5, _ = find(voter_side, "SOL_PEDIDO_ENVIADO", fase=5, ok=True)
    t_dup, _ = find(voter_side, "SOL_STATUS", fase=5, status="duplicada")
    t_al, al = find(board_side, "SOL_MESA_ALERTA")
    step("2. Segundo pedido para o mesmo nome -> DUPLICADA (alerta na Mesa)", [
        (t_p4 is not None and t_pend4 is not None, "1º pedido do nome não ficou pendente"),
        (t_mesa4 is not None, "Mesa não viu o 1º pedido na fila"),
        (t_p5 is not None, "segundo pedido não saiu"),
        (t_dup is not None, f"esperava duplicada, último status: {status_final(5)[1]}"),
        (bool(al and al.get("nome") == SOL_NOME_DUPLICADA), f"alerta da Mesa ({al})"),
    ], t_p5, t_dup)

    t_p1, _ = find(voter_side, "SOL_PEDIDO_ENVIADO", fase=1, ok=True)
    t_dec1, dec1 = find(board_side, "SOL_MESA_DECIDIU", nome=SOL_FORA_NOME, acao="recusada")
    t_rec1, _ = find(voter_side, "SOL_STATUS", fase=1, status="recusada")
    t_p2, _ = find(voter_side, "SOL_PEDIDO_ENVIADO", fase=2, ok=True)
    t_apr2, apr2 = find(voter_side, "SOL_STATUS", fase=2, status="aprovada")
    t_vot2, vot2 = find(voter_side, "RECEIPT", phase="sol2")
    step("3. Fora do rol -> Mesa recusa -> RECUSADA -> pede de novo -> aprovada", [
        (t_p1 is not None, "pedido fora do rol não saiu"),
        (bool(dec1 and dec1.get("ok")), f"Mesa não recusou ({dec1})"),
        (t_rec1 is not None, f"esperava recusada, último status: {status_final(1)[1]}"),
        (t_p2 is not None, "novo pedido não saiu"),
        (bool(apr2 and apr2.get("token_len") == 4), f"aprovação/Token do 2º pedido ({apr2})"),
        (bool(vot2 and vot2.get("status") == "ACEITO"), f"recibo do voto com esse Token ({vot2})"),
    ], t_p1, t_vot2 or t_apr2)

    t_fch, fch = find(board_side, "SOL_MESA_RECEBIMENTO_FECHADO")
    t_p6, p6 = find(voter_side, "SOL_PEDIDO_ENVIADO", fase=6)
    t_st6, st6 = status_final(6)
    step("4. Mesa fecha o recebimento -> pedido novo -> FECHADA", [
        (bool(fch and fch.get("ok") and fch.get("abertas") is False), f"Mesa não fechou ({fch})"),
        (p6 is not None, "pedido novo não saiu"),
        (bool(st6 and st6.get("status") == "fechada"), f"esperava fechada, veio {st6}"),
    ], t_fch, t_st6)

    ok = all(s["ok"] for s in steps)
    res = {
        "name": f"{name} · Solicitação",
        "mesa": board_side,
        "delegado": voter_side,
        "ok": ok,
        "steps": steps,
        "raw_errors": raw_errors,
        "screenshots": dict(screens.done),
        "evidencias": out_dir,
    }
    if out_dir:
        with open(os.path.join(out_dir, "resumo.json"), "w", encoding="utf-8") as f:
            json.dump(res, f, ensure_ascii=False, indent=2)
    return res


def main() -> int:
    parser = argparse.ArgumentParser(description="E2E físico BLE Mesh: iPhone (wireless) <-> Android 11")
    parser.add_argument("--ios-device", help="UDID do iPhone")
    parser.add_argument("--android-device", help="Serial ou ip:porta do Android no adb")
    parser.add_argument("--timeout", type=float, default=45.0, help="Timeout por cenário (suíte spike), em segundos")
    parser.add_argument("--sol-timeout", type=float, default=180.0, help="Timeout por cenário (suíte sol), em segundos")
    parser.add_argument("--scenario", choices=["both", "A", "B"], default="both")
    parser.add_argument("--suite", choices=["all", "spike", "sol"], default="all")
    parser.add_argument("--evidencias", help="Pasta para logs, eventos e screenshots")
    args = parser.parse_args()

    ios_udid = args.ios_device or find_ios_device()
    android_serial = args.android_device or find_android_device()
    print(f"Dispositivos: iOS={ios_udid} | Android={android_serial}", flush=True)

    ev_dir = None
    if args.evidencias:
        ev_dir = os.path.join(args.evidencias, datetime.datetime.now().strftime("%Y%m%d-%H%M%S"))
        os.makedirs(ev_dir, exist_ok=True)
        print(f"Evidências em {ev_dir}", flush=True)

    cenarios = []
    if args.scenario in ("both", "A"):
        cenarios.append(("Cenário A", "ios"))
    if args.scenario in ("both", "B"):
        cenarios.append(("Cenário B", "android"))

    results = []
    sol_results = []
    for i, (nome, mesa) in enumerate(cenarios):
        if args.suite in ("all", "spike"):
            if results or sol_results:
                time.sleep(2.0)
            results.append(run_scenario(nome, mesa, ios_udid, android_serial, args.timeout))
        if args.suite in ("all", "sol"):
            if results or sol_results:
                time.sleep(2.0)
            sol_results.append(run_sol_scenario(nome, mesa, ios_udid, android_serial, args.sol_timeout, ev_dir))

    print("\n================ RESUMO E2E FÍSICO ================")
    all_ok = True
    for r in results:
        status = "PASS" if r["ok"] else "FAIL"
        mtus = ", ".join(f"{p['id'][:10]}=MTU {p['mtu']}" for p in r["peers"]) or "-"
        print(
            f"[{status}] {r['name']} | SAS={r['sas']} | ACEITO={r['latency_ms']} ms | "
            f"JA_VOTOU={r['dup_latency_ms']} ms | {mtus} | "
            f"frames(TX={r['board_frames_tx']}, RX={r['voter_frames_rx']})"
        )
        if not r["ok"]:
            all_ok = False
            for f in r["failures"]:
                print(f"       FALHA: {f}")
    for r in sol_results:
        status = "PASS" if r["ok"] else "FAIL"
        print(f"[{status}] {r['name']} (Mesa={r['mesa']}, Delegado={r['delegado']})")
        for st in r["steps"]:
            tempo = f"{st['duracao_s']} s" if st["duracao_s"] is not None else "-"
            print(f"   [{'PASS' if st['ok'] else 'FAIL'}] {st['passo']} | {tempo} (t={st['inicio_s']}→{st['fim_s']})")
            for f in st["falhas"]:
                print(f"         FALHA: {f}")
        if not r["ok"]:
            all_ok = False
    if ev_dir:
        with open(os.path.join(ev_dir, "resumo.json"), "w", encoding="utf-8") as f:
            json.dump({"spike": results, "sol": sol_results}, f, ensure_ascii=False, indent=2)
    return 0 if all_ok else 1


if __name__ == "__main__":
    sys.exit(main())
