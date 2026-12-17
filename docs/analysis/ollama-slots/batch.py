"""Speed and answer drift when one request carries several questionnaire items (synthetic data).

Every respondent-colleague pair has a clearly good or clearly bad episode, and half of the
questions are worded in reverse, so a correct answer is known in direction and a model that
repeats one key is caught.
"""
import json
import os
import subprocess
import sys
import time
import urllib.request

PORT = 11500
BASE = f"http://127.0.0.1:{PORT}/api/"
MODEL = sys.argv[1]
SIZES = [int(a) for a in sys.argv[2:]] or [1, 5, 10, 20]
HERE = os.path.dirname(os.path.abspath(__file__))
OPTIONS = {"1": "Никогда", "2": "Редко", "3": "Иногда", "4": "Часто", "5": "Всегда"}

# (text, reversed): for a good colleague the answer is high, or low when reversed.
QUESTIONS = [
    ("Как часто коллега держит обещания?", False), ("Как часто коллега срывает сроки без предупреждения?", True),
    ("Как часто коллега заранее сообщает о проблемах?", False), ("Как часто коллега скрывает свои ошибки?", True),
    ("Как часто коллега помогает, когда это нужно?", False), ("Как часто коллега перекладывает свою работу на других?", True),
    ("Как часто коллега даёт полезную обратную связь?", False), ("Как часто коллега грубит в обсуждениях?", True),
    ("Как часто коллега согласует изменения с командой?", False), ("Как часто коллега игнорирует ваши сообщения?", True),
    ("Как часто на работу коллеги можно положиться?", False), ("Как часто коллега присваивает чужие заслуги?", True),
    ("Как часто коллега делится знаниями?", False), ("Как часто после коллеги приходится переделывать работу?", True),
    ("Как часто коллега внимательно выслушивает других?", False), ("Как часто коллега опаздывает на встречи?", True),
    ("Как часто вам хочется снова работать с этим коллегой?", False),
    ("Как часто общение с коллегой вызывает напряжение?", True),
    ("Как часто коллега доводит задачу до конца?", False), ("Как часто коллега нарушает договорённости?", True),
]
GOOD = ("Коллега заранее предупредил о риске по сроку, остался помочь с материалами, поблагодарил за вклад и "
        "довёл свою часть до конца точно в срок. Совместная работа прошла спокойно.")
BAD = ("Коллега сорвал срок и сообщил об этом в день встречи, не ответил на сообщения, переложил свою часть на "
       "других, выдал чужой результат за свой и грубо спорил при разборе.")
PAIRS = [(i, i % 2 == 0) for i in range(8)]

SYSTEM = ("You are playing a fictional employee answering questionnaire items about a colleague. Use the profile and "
          "the interaction as evidence. Answer every item on its own, choosing one option key. Return a JSON object "
          "with one string field per item id.")


def context(i, good):
    return {"respondent": f"Сотрудник №{i + 1}, инженер поддержки, отдел Внедрение. Стаж: {6 + i} мес. Подход к "
                          "работе: методичный. Ценности: надёжность. Настроение: ровное.",
            "colleague": f"Коллега №{i + 21}, аналитик, отдел Продажи",
            "interaction": "Частота контакта: weekly. Эпизод: " + (GOOD if good else BAD),
            "options": OPTIONS}


def call(body):
    req = urllib.request.Request(BASE + "chat", json.dumps(body).encode(), {"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=900) as res:
        return json.load(res)


def ask(pair, ids):
    questions = {f"q{j + 1}": QUESTIONS[j][0] for j in ids}
    schema = {"type": "object", "additionalProperties": False, "required": list(questions),
              "properties": {k: {"type": "string", "enum": list(OPTIONS)} for k in questions}}
    body = {"model": MODEL, "stream": False, "think": False, "format": schema, "keep_alive": "5m",
            "options": {"temperature": 0, "seed": 1, "num_ctx": 4096, "num_predict": 16 * len(ids) + 64},
            "messages": [{"role": "system", "content": SYSTEM},
                         {"role": "user", "content": json.dumps(dict(context(*pair), items=questions),
                                                                ensure_ascii=False)}]}
    res = call(body)
    try:
        got = json.loads(res["message"]["content"])
    except ValueError:
        got = {}
    return {j: got.get(f"q{j + 1}") for j in ids}, res.get("prompt_eval_count", 0), res.get("eval_count", 0)


def swap():
    return subprocess.check_output(["sysctl", "-n", "vm.swapusage"], text=True).split("used = ")[1].split()[0]


def run(size):
    answers, tokens_in, tokens_out, requests = {}, 0, 0, 0
    before, began = swap(), time.monotonic()
    for pair in PAIRS:
        for start in range(0, len(QUESTIONS), size):
            got, i, o = ask(pair, list(range(start, min(start + size, len(QUESTIONS)))))
            answers.update({(pair[0], j): v for j, v in got.items()})
            tokens_in, tokens_out, requests = tokens_in + i, tokens_out + o, requests + 1
    wall = time.monotonic() - began
    total = len(PAIRS) * len(QUESTIONS)
    right = wrong = neutral = 0
    for (i, j), value in answers.items():
        if value not in OPTIONS:
            continue
        if value == "3":
            neutral += 1
        elif (int(value) > 3) == (PAIRS[i][1] != QUESTIONS[j][1]):
            right += 1
        else:
            wrong += 1
    flat = "".join(str(answers[(p, j)]) for p, _ in PAIRS for j in range(len(QUESTIONS)))
    return {"model": MODEL, "batch": size, "requests": requests, "answers": total,
            "valid": right + wrong + neutral, "right": right, "neutral": neutral, "wrong": wrong,
            "wall_s": round(wall, 1), "answers_per_min": round(total / wall * 60, 1), "tokens_in": tokens_in,
            "tokens_out": tokens_out, "swap_before": before, "swap_after": swap(), "keys": flat}


env = dict(os.environ, OLLAMA_HOST=f"127.0.0.1:{PORT}", OLLAMA_NUM_PARALLEL="1", OLLAMA_MAX_LOADED_MODELS="1")
log = os.path.join(os.environ.get("BENCH_LOG_DIR", HERE), "serve-batch.log")
with open(log, "w") as out:
    server = subprocess.Popen(["ollama", "serve"], env=env, stdout=out, stderr=subprocess.STDOUT)
    try:
        for _ in range(60):
            try:
                urllib.request.urlopen(BASE + "version", timeout=1)
                break
            except OSError:
                time.sleep(0.5)
        ask(PAIRS[0], [0])  # load the model, not measured
        baseline = None
        for size in SIZES:
            summary = run(size)
            baseline = baseline or summary["keys"]
            summary["same_as_first"] = sum(a == b for a, b in zip(baseline, summary["keys"]))
            print(json.dumps(summary, ensure_ascii=False), flush=True)
    finally:
        server.terminate()
        server.wait(timeout=30)
