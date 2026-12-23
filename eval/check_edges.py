#!/usr/bin/env python3
"""Locate the source line behind every hand-collected edge in ground_truth.json.

usage: check_edges.py WORKDIR > edge-evidence.csv   (after prepare.py; needs network)

Fails if an edge has no rule or its pattern is not found at the pinned commit.
"""
import concurrent.futures as cf, csv, glob, json, os, re, subprocess, sys

HERE = os.path.dirname(os.path.abspath(__file__))
WORK = os.path.abspath(sys.argv[1])
GT = json.load(open(f"{HERE}/ground_truth.json"))
SUBJ = {s["name"]: s for s in json.load(open(f"{HERE}/subjects.json"))["subjects"]}
SS = GT["sock-shop"]["source_commits"]


def rules():
    """(system, caller, callee) -> (sock-shop repo or None, file, pattern)"""
    r = {}
    ob = "online-boutique"
    env = {"productcatalogservice": "PRODUCT_CATALOG", "currencyservice": "CURRENCY", "cartservice": "CART",
           "recommendationservice": "RECOMMENDATION", "checkoutservice": "CHECKOUT", "shippingservice": "SHIPPING",
           "adservice": "AD", "emailservice": "EMAIL", "paymentservice": "PAYMENT"}
    for a in ("frontend", "checkoutservice"):
        for b in GT[ob]["edges"][a]:
            r[ob, a, b] = (None, f"src/{a}/main.go", rf'mustMapEnv\(.*"{env[b]}_SERVICE_ADDR"')
    r[ob, "recommendationservice", "productcatalogservice"] = (None, "src/recommendationservice/recommendation_server.py", r"PRODUCT_CATALOG_SERVICE_ADDR")
    r[ob, "loadgenerator", "frontend"] = (None, "kubernetes-manifests/loadgenerator.yaml", r'value: "frontend:80"')

    ba = "bank-of-anthos"
    for b, v in {"ledgerwriter": "TRANSACTIONS", "userservice": "USERSERVICE", "balancereader": "BALANCES",
                 "transactionhistory": "HISTORY", "contacts": "CONTACTS"}.items():
        r[ba, "frontend", b] = (None, "src/frontend/frontend.py", rf"environ.get\('{v}_API_ADDR'")
    j = "src/ledger/{0}/src/main/java/anthos/samples/bankofanthos/{0}/{1}"
    r[ba, "ledgerwriter", "balancereader"] = (None, j.format("ledgerwriter", "LedgerWriterController.java"), r"BALANCES_API_ADDR")
    for a, c in {"ledgerwriter": "LedgerWriter", "balancereader": "BalanceReader", "transactionhistory": "TransactionHistory"}.items():
        r[ba, a, "ledger-db"] = (None, j.format(a, c + "Application.java"), r"SPRING_DATASOURCE_URL")
    for a in ("userservice", "contacts"):
        r[ba, a, "accounts-db"] = (None, f"src/accounts/{a}/{a}.py", r"ACCOUNTS_DB_URI")
    r[ba, "loadgenerator", "frontend"] = (None, "kubernetes-manifests/loadgenerator.yaml", r'value: "?frontend:80')

    ss = "sock-shop"
    for b in ("catalogue", "carts", "orders", "user"):
        r[ss, "front-end", b] = ("front-end", "api/endpoints.js", rf"http://{b}%s")
    r[ss, "front-end", "session-db"] = ("front-end", "config.js", r'host: "session-db"')
    cfg = "src/main/java/works/weave/socks/orders/"
    for b in ("payment", "shipping"):
        r[ss, "orders", b] = ("orders", cfg + "config/OrdersConfigurationProperties.java", rf'Hostname\("{b}"\)')
    r[ss, "orders", "user"] = ("orders", cfg + "controllers/OrdersController.java", r"getResource\(item\.customer")
    r[ss, "orders", "carts"] = ("orders", cfg + "controllers/OrdersController.java", r"getDataList\(item\.items")
    for a in ("orders", "carts"):
        r[ss, a, f"{a}-db"] = (a, "src/main/resources/application.properties", rf"{a}-db")
    r[ss, "catalogue", "catalogue-db"] = ("catalogue", "cmd/cataloguesvc/main.go", r"tcp\(catalogue-db")
    r[ss, "user", "user-db"] = (None, "deploy/kubernetes/manifests/25-user-dep.yaml", r"user-db:27017")
    for a in ("shipping", "queue-master"):
        r[ss, a, "rabbitmq"] = (a, "src/main/resources/application.properties", r"rabbitmq.host=rabbitmq")

    hr, h = "hotel-reservation", "hotelReservation/"
    for b, n in {"search": "search", "profile": "profile", "reccomend": "recommendation", "user": "user", "reserve": "reservation"}.items():
        r[hr, "frontend", b] = (None, h + "services/frontend/server.go", rf'"srv-{n}"')
    for b in ("geo", "rate"):
        r[hr, "search", b] = (None, h + "services/search/server.go", rf'Client\("srv-{b}"')
    cmd = {"reccomend": "recommendation", "reserve": "reservation"}
    for a in GT[hr]["edges"]:
        for b in ("consul", "jaeger"):
            r[hr, a, b] = (None, f"{h}cmd/{cmd.get(a, a)}/main.go", rf'result\["{b}Address"\]')

    ak, m = "aks-store", "kustomize/base/"
    r[ak, "makeline-service", "rabbitmq"] = (None, m + "makeline-service.yaml", r"amqp://rabbitmq")
    r[ak, "makeline-service", "documentdb"] = (None, m + "makeline-service.yaml", r"mongodb://documentdb")
    r[ak, "order-service", "rabbitmq"] = (None, m + "order-service.yaml", r'value: "rabbitmq"')
    for a in ("store-front", "store-admin"):
        for b in GT[ak]["edges"][a]:
            r[ak, a, b] = (None, f"src/{a}/nginx.conf", rf"^\s*proxy_pass http://{b}:")
    r[ak, "virtual-customer", "order-service"] = (None, m + "virtual-customer.yaml", r"http://order-service")
    r[ak, "virtual-worker", "makeline-service"] = (None, m + "virtual-worker.yaml", r"http://makeline-service")

    ts = "teastore"
    for a, bs in GT[ts]["edges"].items():
        for b in bs:
            short = b.split("-")[1]
            if short in ("db", "registry"):
                var = "DB_HOST" if short == "db" else "REGISTRY_HOST"
                r[ts, a, b] = (None, "examples/kubernetes/teastore-clusterip.yaml", ("env", a, var, b))
            else:
                r[ts, a, b] = (None, f"services/tools.descartes.teastore.{a.split('-')[1]}/src/main", rf"Service\.{short.upper()}\b")
    return r


def text(system, repo, path):
    if repo:
        url = f"https://raw.githubusercontent.com/microservices-demo/{repo}/{SS[repo]}/{path}"
        out = subprocess.run(["curl", "-sfL", "-m", "30", url], text=True, capture_output=True, check=True).stdout
        return [(path, out)]
    root = f"{WORK}/repos/{system}"  # checked out at the pinned commit by prepare.py
    full = f"{root}/{path}"
    files = [full] if os.path.isfile(full) else sorted(glob.glob(f"{full}/**/*.java", recursive=True))
    return [(os.path.relpath(f, root), open(f).read()) for f in files]


def checkout(system):
    """Fetch every needed source file of one repository in a single batch."""
    paths = {p for (s, _, _), (repo, p, _) in R.items() if s == system and not repo}
    root = f"{WORK}/repos/{system}"
    head = subprocess.run(["git", "-C", root, "rev-parse", "HEAD"], text=True, capture_output=True, check=True).stdout.strip()
    assert head == SUBJ[system]["commit"], f"{system} is not at its pinned commit"
    subprocess.run(["git", "-C", root, "sparse-checkout", "add", *(f"/{p}" for p in sorted(paths))], check=True, capture_output=True)


def find(sources, pat):
    for f, body in sources:
        lines = body.splitlines()
        if isinstance(pat, tuple):  # variable inside one Deployment of a multi-document file
            _, owner, var, value = pat
            here = None
            for i, l in enumerate(lines):
                if re.match(r"  name: ", l):
                    here = l.split()[1]
                if here == owner and l.strip() == f"- name: {var}" and value in lines[i + 1]:
                    return f, i + 2
            continue
        for i, l in enumerate(lines):
            if re.search(pat, l) and not l.lstrip().startswith(("//", "* ", "import")):
                return f, i + 1
    return None


R, missing, n = rules(), [], 0
with cf.ThreadPoolExecutor(8) as ex:
    list(ex.map(checkout, [s for s in GT if s != "_comment"]))
    keys = sorted({(k[0], v[0], v[1]) for k, v in R.items()}, key=str)
    cache = dict(zip(keys, ex.map(lambda k: text(*k), keys)))
w = csv.writer(sys.stdout, lineterminator="\n")
w.writerow(["system", "caller", "callee", "source"])
for system in GT:
    if system == "_comment":
        continue
    for a, bs in GT[system]["edges"].items():
        for b in bs:
            repo, path, pat = R[system, a, b]
            hit = find(cache[system, repo, path], pat)
            if not hit:
                missing.append((system, a, b))
                continue
            base = f"https://github.com/microservices-demo/{repo}/blob/{SS[repo]}" if repo else f"{SUBJ[system]['url']}/blob/{SUBJ[system]['commit']}"
            w.writerow([system, a, b, f"{base}/{hit[0]}#L{hit[1]}"])
            n += 1
print(f"{n} edges located, {len(missing)} missing: {missing}", file=sys.stderr)
sys.exit(bool(missing))
