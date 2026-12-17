"""Throughput of a private Ollama instance at 1, 2 and 4 slots on synthetic survey answers."""
import concurrent.futures as futures
import json
import os
import subprocess
import sys
import time
import urllib.request

PORT = 11500
BASE = f"http://127.0.0.1:{PORT}/api/"
MODEL = sys.argv[1]
SLOTS = [int(a) for a in sys.argv[2:]] or [1, 2, 4]
REQUESTS = 24
HERE = os.path.dirname(os.path.abspath(__file__))

SYSTEM = ("You are playing a fictional employee answering one questionnaire item. Choose exactly one supplied "
          "option key. Return a JSON object with the string field answer.")
QUESTIONS = ["Как часто коллега согласует изменения сроков?", "Как часто коллега давал обратную связь?",
             "Насколько коллега держит обещания?", "Насколько открыто коллега говорит о проблемах?"]
OPTIONS = {"1": "Никогда", "2": "Редко", "3": "Иногда", "4": "Часто", "5": "Всегда"}
SCHEMA = {"type": "object", "properties": {"answer": {"type": "string", "enum": list(OPTIONS)}},
          "required": ["answer"], "additionalProperties": False}


def prompt(i):
    return json.dumps({
        "respondent": f"Сотрудник №{i + 1}, инженер поддержки, отдел Внедрение. Стаж: {6 + i} мес. Специализации: "
                      "интеграции, диагностика. Подход к работе: методичный. Ценности: надёжность. Настроение: "
                      "ровное. Цели: сократить повторные обращения. Недавняя работа: разбор сбоя выгрузки отчётов.",
        "colleague": f"Коллега №{i % 7 + 1}, аналитик, отдел Продажи",
        "interaction": "Частота контакта: weekly. Напряжённость: medium. Эпизод: коллега перенёс срок демонстрации "
                       "и сообщил об этом в день встречи, но потом помог подготовить материалы.",
        "question": QUESTIONS[i % len(QUESTIONS)],
        "options": OPTIONS,
    }, ensure_ascii=False)


def call(path, body, timeout=600):
    req = urllib.request.Request(BASE + path, json.dumps(body).encode(), {"Content-Type": "application/json"})
    return urllib.request.urlopen(req, timeout=timeout)


def ask(i):
    body = {"model": MODEL, "stream": True, "think": False, "format": SCHEMA, "keep_alive": "5m",
            "options": {"temperature": 0, "seed": 1, "num_ctx": 4096, "num_predict": 64},
            "messages": [{"role": "system", "content": SYSTEM}, {"role": "user", "content": prompt(i)}]}
    start, first, text, last = time.monotonic(), None, "", {}
    with call("chat", body) as res:
        for line in res:
            last = json.loads(line)
            if "error" in last:
                raise RuntimeError(last["error"])
            text += last.get("message", {}).get("content", "")
            if first is None:
                first = time.monotonic()
    try:
        answer = json.loads(text)["answer"]
    except (ValueError, KeyError):
        answer = None
    return {"i": i, "start": start, "first": first, "end": time.monotonic(), "answer": answer,
            "in": last.get("prompt_eval_count", 0), "out": last.get("eval_count", 0)}


def swap():
    return subprocess.check_output(["sysctl", "-n", "vm.swapusage"], text=True).split("used = ")[1].split()[0]


def run(slots):
    env = dict(os.environ, OLLAMA_HOST=f"127.0.0.1:{PORT}", OLLAMA_NUM_PARALLEL=str(slots),
               OLLAMA_MAX_LOADED_MODELS="1")
    log = os.path.join(HERE, f"serve-{MODEL.replace(':', '-')}-{slots}.log")
    with open(log, "w") as out:
        server = subprocess.Popen(["ollama", "serve"], env=env, stdout=out, stderr=subprocess.STDOUT)
        try:
            for _ in range(60):
                try:
                    urllib.request.urlopen(BASE + "version", timeout=1)
                    break
                except OSError:
                    time.sleep(0.5)
            before = swap()
            for i in range(slots):  # load the model, not measured
                ask(100 + i)
            began = time.monotonic()
            with futures.ThreadPoolExecutor(slots) as pool:
                results = list(pool.map(ask, range(REQUESTS)))
            wall = time.monotonic() - began
            # Server-side overlap: requests whose first token arrived before another request finished generating.
            events = sorted([(r["first"], 1) for r in results] + [(r["end"], -1) for r in results])
            active = peak = 0
            for _, step in events:
                active += step
                peak = max(peak, active)
            ps = subprocess.check_output(["ollama", "ps"], env=env, text=True).strip().splitlines()[-1]
            latency = sorted(r["end"] - r["start"] for r in results)
            summary = {"model": MODEL, "slots": slots, "wall_s": round(wall, 1),
                       "answers_per_min": round(REQUESTS / wall * 60, 1), "peak_overlap": peak,
                       "p50_s": round(latency[len(latency) // 2], 2), "p95_s": round(latency[int(len(latency) * .95)], 2),
                       "latencies": [round(x, 1) for x in latency], "valid": sum(r["answer"] in OPTIONS for r in results), "tokens_in": sum(r["in"] for r in results),
                       "tokens_out": sum(r["out"] for r in results), "swap_before": before, "swap_after": swap(),
                       "answers": "".join(str(r["answer"]) for r in results), "ps": ps}
            print(json.dumps(summary, ensure_ascii=False), flush=True)
        finally:
            server.terminate()
            server.wait(timeout=30)


for n in SLOTS:
    run(n)
