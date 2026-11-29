"""Create or update example processes in a running Process Runner through its API.
Usage: python3 scripts/seed.py http://127.0.0.1:8080 <admin user> <password>
Processes are matched by name, so re-running updates them (and resets their data)."""
import json, sys, http.cookiejar, urllib.request
from xml.sax.saxutils import escape, quoteattr

BASE, USER, PW = sys.argv[1], sys.argv[2], sys.argv[3]
jar = http.cookiejar.CookieJar()
op = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(jar))

def api(method, path, body=None):
    req = urllib.request.Request(BASE + path, method=method,
                                 data=None if body is None else json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json"})
    try:
        with op.open(req) as r:
            t = r.read()
            return json.loads(t) if t else None
    except urllib.error.HTTPError as e:
        raise SystemExit(f"{method} {path}: {e.code} {e.read().decode()}")

TAG = {"start": "startEvent", "timer": "startEvent", "webhook": "startEvent", "stop": "endEvent", "if": "exclusiveGateway",
       "else": "exclusiveGateway", "switch": "exclusiveGateway", "bash": "scriptTask", "mail": "sendTask",
       "recv": "receiveTask", "ai": "serviceTask", "call": "callActivity", "http": "serviceTask", "set": "serviceTask",
       "transform": "serviceTask", "wait": "serviceTask", "foreach": "serviceTask"}
SIZE = {"start": (36, 36), "timer": (36, 36), "webhook": (36, 36), "stop": (36, 36), "if": (50, 50), "else": (50, 50),
        "switch": (50, 50)}

def io(ins=(), outs=()):
    """A runner:io block: ins are (name, source, value), outs are (name, key)."""
    return ("<bpmn:extensionElements><runner:io>"
            + "".join(f"<runner:in name={quoteattr(n)} source={quoteattr(s)} value={quoteattr(v)}/>" for n, s, v in ins)
            + "".join(f"<runner:out name={quoteattr(n)} key={quoteattr(k)}/>" for n, k in outs)
            + "</runner:io></bpmn:extensionElements>")

def xml(nodes, flows, settings=None):
    """nodes: (id, type, name, attrs, col, row[, (ins, outs)]), the last one a runner:io (see io()); a timer's
    attrs has "cycle", its schedule; a webhook is a start event with a message definition. flows: (src, dst[, opts]),
    opts a dict of name, condition, order and default (True: the default flow of a switch)."""
    flows = [(f[0], f[1], f[2] if len(f) > 2 else {}) for f in flows]
    default = {s: f"f{i}" for i, (s, d, o) in enumerate(flows) if o.get("default")}
    pos, out = {}, []
    for nid, t, name, attrs, col, row, *mapping in nodes:
        w, h = SIZE.get(t, (110, 80))
        cx, cy = 240 + col * 150, 140 + row * 140  # column 0 starts right of the editor's palette
        pos[nid] = (cx - w / 2, cy - h / 2, w, h)
        a = dict(attrs)
        cycle = a.pop("cycle", None)
        if t in ("if", "else", "switch"): a["kind"] = t
        if t in ("ai", "http", "set", "transform", "wait", "foreach"): a["kind"] = t
        if t == "bash": a.setdefault("shell", "bash")
        at = "".join(f" runner:{k}={quoteattr(v)}" for k, v in a.items())
        if nid in default: at += f' default="{default[nid]}"'
        body = io(*mapping[0]) if mapping else ""
        if t == "timer":
            body = (f'<bpmn:timerEventDefinition id="{nid}_td"><bpmn:timeCycle xsi:type="bpmn:tFormalExpression">'
                    f'{escape(cycle)}</bpmn:timeCycle></bpmn:timerEventDefinition>')
        if t == "webhook":
            body += f'<bpmn:messageEventDefinition id="{nid}_md"/>'
        out.append(f'<bpmn:{TAG[t]} id="{nid}" name={quoteattr(name)}{at}>{body}</bpmn:{TAG[t]}>')
    for i, (s, d, o) in enumerate(flows):
        at = "".join(f" runner:{k}={quoteattr(o[k])}" for k in ("condition", "order") if k in o)
        if "name" in o: at += f" name={quoteattr(o['name'])}"
        out.append(f'<bpmn:sequenceFlow id="f{i}" sourceRef="{s}" targetRef="{d}"{at}/>')
    di = []
    for nid, (x, y, w, h) in pos.items():
        # A gateway's label goes to its upper left, clear of the branches leaving its top, right and bottom corners.
        label = (f'<bpmndi:BPMNLabel><dc:Bounds x="{x - 60}" y="{y - 2}" width="56" height="14"/></bpmndi:BPMNLabel>'
                 if w == 50 else "")
        di.append(f'<bpmndi:BPMNShape id="{nid}_di" bpmnElement="{nid}"><dc:Bounds x="{x}" y="{y}" width="{w}" height="{h}"/>'
                  f'{label}</bpmndi:BPMNShape>')
    for i, (s, d, _) in enumerate(flows):
        sx, sy, sw, sh = pos[s]; dx, dy, dw, dh = pos[d]
        scx, scy, dcx, dcy = sx + sw / 2, sy + sh / 2, dx + dw / 2, dy + dh / 2  # centers: shapes differ in size
        if dcx > scx and sw == 50 and abs(scy - dcy) > 1:  # gateway branch to another row: top or bottom corner
            p = [(scx, sy if dy < sy else sy + sh), (scx, dcy), (dx, dcy)]
        elif dcx > scx:  # forward: right edge -> left edge, with an elbow if rows differ
            p = [(sx + sw, scy)]
            if abs(scy - dcy) > 1:
                p += [(sx + sw + 20, scy), (sx + sw + 20, dcy)]
            p.append((dx, dcy))
        elif dcx == scx:  # same column: straight down or up
            p = [(scx, sy + sh), (dcx, dy)] if dy > sy else [(scx, sy), (dcx, dy + dh)]
        else:  # backward loop: go below both
            low = max(sy + sh, dy + dh) + 40
            p = [(scx, sy + sh), (scx, low), (dcx, low), (dcx, dy + dh)]
        wp = "".join(f'<di:waypoint x="{x}" y="{y}"/>' for x, y in p)
        di.append(f'<bpmndi:BPMNEdge id="f{i}_di" bpmnElement="f{i}">{wp}</bpmndi:BPMNEdge>')
    st = "".join(f" runner:{k}={quoteattr(v)}" for k, v in (settings or {}).items())
    return ('<?xml version="1.0" encoding="UTF-8"?>'
            '<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" '
            'xmlns:bpmndi="http://www.omg.org/spec/BPMN/20100524/DI" xmlns:dc="http://www.omg.org/spec/DD/20100524/DC" '
            'xmlns:di="http://www.omg.org/spec/DD/20100524/DI" xmlns:runner="http://bpmn-runner/schema/1.0" '
            'xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" '
            'id="Definitions_1" targetNamespace="http://bpmn.io/schema/bpmn">'
            f'<bpmn:process id="Process_1" isExecutable="false"{st}>' + "".join(out) + '</bpmn:process>'
            '<bpmndi:BPMNDiagram id="BPMNDiagram_1"><bpmndi:BPMNPlane id="BPMNPlane_1" bpmnElement="Process_1">'
            + "".join(di) + '</bpmndi:BPMNPlane></bpmndi:BPMNDiagram></bpmn:definitions>')

def create(name, nodes, flows, data=None, settings=None):
    existing = {p["name"]: p["id"] for p in api("GET", "/api/processes")}
    body = {"name": name, "xml": xml(nodes, flows, settings)}
    pid = existing.get(name)
    pid = api("PUT", f"/api/processes/{pid}", body)["id"] if pid else api("POST", "/api/processes", body)["id"]
    if data is not None:
        api("PUT", f"/api/processes/{pid}/data", data)
    print(f"{pid}  {name}")
    return pid

api("POST", "/api/login", {"username": USER, "password": PW})

create("01 Hello world",
       [("s", "start", "Start", {}, 0, 0),
        ("greet", "bash", "Greet", {"script": 'echo "greeting=Hello, $RUNNER_NAME!"', "outputVar": "out"}, 1, 0),
        ("e", "stop", "Done", {}, 2, 0)],
       [("s", "greet"), ("greet", "e")], data={"name": "World"})

create("02 Disk check",
       [("s", "start", "Start", {}, 0, 0),
        ("df", "bash", "Measure / usage", {"script": "echo usage=$(df --output=pcent / | tail -1 | tr -dc 0-9)", "outputVar": "df"}, 1, 0),
        ("full", "if", "usage > threshold?", {"condition": "${usage} > ${threshold}"}, 2, 0),
        ("crit", "bash", "Critical", {"script": "echo status=critical", "outputVar": "o"}, 3, 0),
        ("els", "else", "else", {}, 2, 1),
        ("ok", "bash", "OK", {"script": "echo status=ok", "outputVar": "o"}, 3, 1),
        ("e", "stop", "Done", {}, 4, 0)],
       [("s", "df"), ("df", "full"), ("full", "crit"), ("full", "els"), ("els", "ok"), ("crit", "e"), ("ok", "e")],
       data={"threshold": "80"})

create("03 Grade (else-if chain)",
       [("s", "start", "Start", {}, 0, 0),
        ("a", "if", "score >= 90", {"condition": "${score} >= 90"}, 1, 0),
        ("ga", "bash", "Grade A", {"script": "echo grade=A", "outputVar": "o"}, 3, 0),
        ("b", "else", "else if score >= 70", {"condition": "${score} >= 70"}, 1, 1),
        ("gb", "bash", "Grade B", {"script": "echo grade=B", "outputVar": "o"}, 3, 1),
        ("c", "else", "else", {}, 1, 2),
        ("gc", "bash", "Grade C", {"script": "echo grade=C", "outputVar": "o"}, 3, 2),
        ("e", "stop", "Done", {}, 4, 1)],
       [("s", "a"), ("a", "ga"), ("a", "b"), ("b", "gb"), ("b", "c"), ("c", "gc"), ("ga", "e"), ("gb", "e"), ("gc", "e")],
       data={"score": "72"})

create("04 Loop counter",
       [("s", "start", "Start", {}, 0, 0),
        ("reset", "bash", "Reset i", {"script": "echo i=0", "outputVar": "o"}, 1, 0),
        ("inc", "bash", "i = i + 1", {"script": "echo i=$((RUNNER_I + 1))", "outputVar": "o"}, 2, 0),
        ("more", "if", "i < limit?", {"condition": "${i} < ${limit}"}, 3, 0),
        ("els", "else", "else", {}, 4, 0),
        ("e", "stop", "Done", {}, 5, 0)],
       [("s", "reset"), ("reset", "inc"), ("inc", "more"), ("more", "inc"), ("more", "els"), ("els", "e")],
       data={"limit": "5"})

dbl = create("05a Double (callee)",
             [("s", "start", "Start", {}, 0, 0),
              ("d", "bash", "y = 2x", {"script": "echo y=$((RUNNER_X * 2))", "outputVar": "o"}, 1, 0),
              ("e", "stop", "Done", {}, 2, 0)],
             [("s", "d"), ("d", "e")], data={"x": "0"})

create("05b Call demo (caller)",
       [("s", "start", "Start", {}, 0, 0),
        ("c1", "call", "Double n", {"process": dbl, "inputs": "x=n", "outputs": "doubled=y"}, 1, 0),
        ("c2", "call", "Double again", {"process": dbl, "inputs": "x=doubled", "outputs": "quadrupled=y"}, 2, 0),
        ("e", "stop", "Done", {}, 3, 0)],
       [("s", "c1"), ("c1", "c2"), ("c2", "e")], data={"n": "21"})

create("06 AI joke (local Ollama)",
       [("s", "start", "Start", {}, 0, 0),
        ("ask", "ai", "Ask the model", {"system": "Answer in one short sentence.",
                                        "prompt": "Tell a one-line joke about ${topic}.", "outputVar": "joke"}, 1, 0),
        ("e", "stop", "Done", {}, 2, 0)],
       [("s", "ask"), ("ask", "e")], data={"topic": "computers"},
       settings={"aiProvider": "openai", "aiBaseURL": "http://localhost:11434/v1", "aiModel": "qwen2.5-coder:7b"})

create("07 Mail notify (configure SMTP first)",
       [("s", "start", "Start", {}, 0, 0),
        ("m", "mail", "Send report", {"to": "you@example.com", "subject": "Report: ${status}",
                                      "body": "Hello ${name}, the status is ${status}."}, 1, 0),
        ("e", "stop", "Done", {}, 2, 0)],
       [("s", "m"), ("m", "e")], data={"name": "Tester", "status": "ok"})

create("08 Wait for mail (configure IMAP first)",
       [("s", "start", "Start", {}, 0, 0),
        ("r", "recv", "Wait for reply", {"subject": "approve", "outputVar": "reply", "timeoutSec": "60", "pollSec": "10"}, 1, 0),
        ("e", "stop", "Done", {}, 2, 0)],
       [("s", "r"), ("r", "e")])

create("09 Always fails (error demo)",
       [("s", "start", "Start", {}, 0, 0),
        ("bad", "if", "uses unknown var", {"condition": "${missing} == 1"}, 1, 0),
        ("x", "bash", "never", {"script": "echo never=1", "outputVar": "o"}, 2, 0),
        ("els", "else", "else", {}, 1, 1),
        ("e", "stop", "Done", {}, 3, 0)],
       [("s", "bad"), ("bad", "x"), ("bad", "els"), ("x", "e"), ("els", "e")])

create("10 HTTP: fetch JSON",
       [("s", "start", "Start", {}, 0, 0),
        ("get", "http", "GET golang/go", {}, 1, 0,
         ([("url", "text", "https://api.github.com/repos/golang/go")],
          [("status", "http_status"), ("json:stargazers_count", "stars"), ("json:full_name", "repo")])),
        ("e", "stop", "Done", {}, 2, 0)],
       [("s", "get"), ("get", "e")], data={})

create("11 HTTP: ask local Ollama",
       [("s", "start", "Start", {}, 0, 0),
        ("ask", "http", "POST /api/generate", {"timeoutSec": "120"}, 1, 0,
         ([("url", "text", "http://localhost:11434/api/generate"), ("method", "text", "POST"),
           ("headers", "text", "Content-Type: application/json"),
           ("body", "text", '{"model":"qwen2.5-coder:7b","prompt":"${question}","stream":false}')],
          [("status", "http_status"), ("json:response", "answer")])),
        ("e", "stop", "Done", {}, 2, 0)],
       [("s", "ask"), ("ask", "e")], data={"question": "What is BPMN in one sentence?"})

create("12 Set data: calculator",
       [("s", "start", "Start", {}, 0, 0),
        ("calc", "set", "Total, VAT, gross", {}, 1, 0,
         ([("total", "calc", "${price} * ${qty}"), ("vat", "calc", "${total} * 0.27"),
           ("gross", "calc", "${total} + ${vat}"), ("summary", "text", "3 items: ${gross} incl. VAT")], [])),
        ("e", "stop", "Done", {}, 2, 0)],
       [("s", "calc"), ("calc", "e")], data={"price": "19.99", "qty": "3"})

def tr(nid, name, attrs, col, row, value, result):
    """A transform node reading data key value and saving its result to data key result."""
    return (nid, "transform", name, attrs, col, row, ([("value", "data", value)], [("result", result)]))

create("13 Transform: parse text",
       [("s", "start", "Start", {}, 0, 0),
        tr("t1", "trim line", {"op": "trim"}, 1, 0, "line", "clean"),
        tr("t2", "regex ID", {"op": "regex", "arg": r"ID: (\d+)"}, 1, 1, "clean", "id"),
        tr("t3", "split | [1]", {"op": "split", "arg": "|", "arg2": "1"}, 1, 2, "clean", "name"),
        tr("t4", "trim name", {"op": "trim"}, 1, 3, "name", "name"),
        tr("t5", "remove 'Name: '", {"op": "replace", "arg": "Name: ", "arg2": ""}, 2, 0, "name", "name"),
        tr("t6", "upper name", {"op": "upper"}, 2, 1, "name", "name_upper"),
        tr("t7", "length of line", {"op": "length"}, 2, 2, "line", "line_length"),
        tr("t8", "json user.roles.1", {"op": "json", "arg": "user.roles.1"}, 2, 3, "payload", "role"),
        ("e", "stop", "Done", {}, 3, 3)],
       [("s", "t1"), ("t1", "t2"), ("t2", "t3"), ("t3", "t4"), ("t4", "t5"), ("t5", "t6"), ("t6", "t7"),
        ("t7", "t8"), ("t8", "e")],
       data={"line": "  ID: 4711 | Name: Alice | alice@example.com  ",
             "payload": '{"user":{"roles":["admin","dev"]}}'})

create("14 Wait: 5 second pause",
       [("s", "start", "Start", {}, 0, 0),
        ("a", "set", "started", {}, 1, 0, ([("started", "text", "yes")], [])),
        ("w", "wait", "Wait 5 s", {}, 2, 0, ([("seconds", "text", "5")], [("waitedSec", "waited")])),
        ("b", "set", "finished", {}, 3, 0, ([("finished", "text", "yes")], [])),
        ("e", "stop", "Done", {}, 4, 0)],
       [("s", "a"), ("a", "w"), ("w", "b"), ("b", "e")], data={})

def set_(nid, name, col, row, *rows):
    """A set_data node; rows are (key, source, value)."""
    return (nid, "set", name, {}, col, row, (list(rows), []))

create("15 Switch: ticket router",
       [("s", "start", "Start", {}, 0, 1),
        ("route", "switch", "priority?", {}, 1, 1),
        set_("hi", "queue = urgent", 2, 0, ("queue", "text", "urgent")),
        set_("med", "queue = normal", 2, 1, ("queue", "text", "normal")),
        set_("low", "queue = backlog", 2, 2, ("queue", "text", "backlog")),
        ("e", "stop", "Done", {}, 3, 1)],
       [("s", "route"),
        ("route", "hi", {"name": "high", "condition": "${priority} == high", "order": "1"}),
        ("route", "med", {"name": "medium", "condition": "${priority} == medium", "order": "2"}),
        ("route", "low", {"name": "default", "default": True}),
        ("hi", "e"), ("med", "e"), ("low", "e")],
       data={"priority": "medium"})

create("16 For each: double a list",
       [("s", "start", "Start", {}, 0, 0),
        ("each", "foreach", "for each: 05a Double", {"process": dbl, "itemKey": "x"}, 1, 0,
         ([("items", "data", "items")], [("collect:y", "doubled_list"), ("count", "n")])),
        ("e", "stop", "Done", {}, 2, 0)],
       [("s", "each"), ("each", "e")], data={"items": "1,2,3,4"})

create("17 Timer: heartbeat every minute (off by default)",
       [("s", "timer", "Every minute", {"cycle": "1m"}, 0, 0),
        set_("beat", "beats + 1, last = alive", 1, 0, ("beats", "calc", "${beats} + 1"), ("last", "text", "alive")),
        ("e", "stop", "Done", {}, 2, 0)],
       [("s", "beat"), ("beat", "e")], data={"beats": "0"})

create("18 Scheduled disk check (off by default)",
       [("s", "timer", "Every 15 min", {"cycle": "*/15 * * * *"}, 0, 0),
        ("df", "bash", "Measure / usage", {}, 0, 1,
         ([("script", "text", "echo usage=$(df --output=pcent / | tail -1 | tr -dc 0-9)")], [("kv:usage", "usage")])),
        ("lvl", "switch", "usage level?", {}, 1, 1),
        set_("crit", "level = critical", 2, 0, ("level", "text", "critical")),
        set_("warn", "level = warning", 2, 1, ("level", "text", "warning")),
        set_("ok", "level = ok", 2, 2, ("level", "text", "ok")),
        ("hook", "if", "webhook set?", {}, 3, 0, ([("condition", "text", '${webhook_url} != ""')], [])),
        ("nohook", "else", "else", {}, 3, 1),
        ("post", "http", "POST webhook", {}, 4, 0,
         ([("url", "text", "${webhook_url}"), ("method", "text", "POST"),
           ("headers", "text", "Content-Type: application/json"),
           ("body", "text", '{"text":"disk / is ${usage}% full (${level})"}')],
          [("status", "webhook_status")])),
        ("e", "stop", "Done", {}, 4, 2)],
       [("s", "df"), ("df", "lvl"),
        ("lvl", "crit", {"name": "> 90", "condition": "${usage} > 90", "order": "1"}),
        ("lvl", "warn", {"name": "> 75", "condition": "${usage} > 75", "order": "2"}),
        ("lvl", "ok", {"name": "default", "default": True}),
        ("crit", "hook"), ("warn", "hook"), ("hook", "post"), ("hook", "nohook"), ("post", "e"), ("nohook", "e"),
        ("ok", "e")],
       data={"webhook_url": ""})

create("19 Webhook: ticket intake (off by default)",
       [("s", "webhook", "POST a ticket", {}, 0, 1,
         ([], [("json:title", "title"), ("json:priority", "priority"), ("header:User-Agent", "client")])),
        ("route", "switch", "priority?", {}, 1, 1),
        set_("hi", "queue = urgent", 2, 0, ("queue", "text", "urgent")),
        set_("med", "queue = normal", 2, 1, ("queue", "text", "normal")),
        set_("low", "queue = backlog", 2, 2, ("queue", "text", "backlog")),
        set_("sum", "summary", 3, 1, ("summary", "text", "${title} → ${queue}")),
        ("e", "stop", "Done", {}, 4, 1)],
       [("s", "route"),
        ("route", "hi", {"name": "high", "condition": "${priority} == high", "order": "1"}),
        ("route", "med", {"name": "medium", "condition": "${priority} == medium", "order": "2"}),
        ("route", "low", {"name": "default", "default": True}),
        ("hi", "sum"), ("med", "sum"), ("low", "sum"), ("sum", "e")],
       data={"title": "(no ticket yet)", "priority": "low"})
