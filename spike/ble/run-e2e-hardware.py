#!/usr/bin/env python3
"""
Orquestrador E2E físico sem toque manual para o Spike BLE Mesh (Fase 2):
- iPhone (wireless via `xcrun devicectl device process launch --console`)
- Android 11 (via `adb` USB ou wireless `adb connect <ip>:5555`)

Executa automaticamente:
  - Cenário A: iPhone como Mesa <-> Android 11 como Delegado
  - Cenário B: Android 11 como Mesa <-> iPhone como Delegado

Em ambos os sentidos valida:
  1. Autoteste `vectors_v1.json` (5 checks) nos dois aparelhos
  2. Descoberta BLE + conferência do SAS de 4 dígitos
  3. Entrega fragmentada da CEDULA (20 votáveis, ~1 KB via GATT)
  4. Voto cifrado E2EE (87B) -> recibo ACEITO (< 5000 ms)
  5. Voto duplicado com mesmo token -> recibo JA_VOTOU
  6. Encerramento do escrutínio -> segredos RAM zerados (ADR-0013) + RESULTADO assinado
"""

import argparse
import json
import os
import queue
import subprocess
import sys
import tempfile
import threading
import time

BUNDLE_ID = "app.votacao.blespike"
ANDROID_PKG = "app.votacao.blespike"
ANDROID_ACT = "app.votacao.blespike/.MainActivity"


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


def reader_thread(proc: subprocess.Popen, source: str, out_q: queue.Queue):
    assert proc.stdout is not None
    for line in proc.stdout:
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


def start_android_logcat(serial: str) -> subprocess.Popen:
    subprocess.run(["adb", "-s", serial, "logcat", "-c"], check=False)
    return subprocess.Popen(
        ["adb", "-s", serial, "logcat", "-v", "brief", "-s", "SPIKE_EVENT:I"],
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
        if not v or not v.get("ok"):
            failures.append(f"{side}:VECTORS falhou ({v})")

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


def main() -> int:
    parser = argparse.ArgumentParser(description="E2E físico BLE Mesh: iPhone (wireless) <-> Android 11")
    parser.add_argument("--ios-device", help="UDID do iPhone")
    parser.add_argument("--android-device", help="Serial ou ip:porta do Android no adb")
    parser.add_argument("--timeout", type=float, default=45.0, help="Timeout por cenário em segundos")
    parser.add_argument("--scenario", choices=["both", "A", "B"], default="both")
    args = parser.parse_args()

    ios_udid = args.ios_device or find_ios_device()
    android_serial = args.android_device or find_android_device()
    print(f"Dispositivos: iOS={ios_udid} | Android={android_serial}", flush=True)

    results = []
    if args.scenario in ("both", "A"):
        results.append(run_scenario("Cenário A", "ios", ios_udid, android_serial, args.timeout))
    if args.scenario in ("both", "B"):
        time.sleep(2.0)
        results.append(run_scenario("Cenário B", "android", ios_udid, android_serial, args.timeout))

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
    return 0 if all_ok else 1


if __name__ == "__main__":
    sys.exit(main())
