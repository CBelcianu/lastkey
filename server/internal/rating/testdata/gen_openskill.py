"""Generates openskill_reference.json, the expected values that pin our
OpenSkill implementation to the reference Python package.

    python3 -m venv /tmp/os && /tmp/os/bin/pip install openskill==6.2.0
    /tmp/os/bin/python3 gen_openskill.py > openskill_reference.json
"""

import json
import random

import openskill
from openskill.models import PlackettLuce

model = PlackettLuce()  # library defaults, which our DefaultOpenSkill mirrors
rng = random.Random(20261203)


def rate(players, ranks):
    """players: [(mu, sigma)], ranks: 1 is the winner, equal ranks tie."""
    teams = [[model.rating(mu=mu, sigma=sigma)] for mu, sigma in players]
    out = model.rate(teams, ranks=list(ranks))
    return [{"mu": t[0].mu, "sigma": t[0].sigma} for t in out]


def case(name, players, ranks):
    return {
        "name": name,
        "players": [{"mu": mu, "sigma": sigma} for mu, sigma in players],
        "ranks": list(ranks),
        "want": rate(players, ranks),
    }


NEW = (25.0, 25.0 / 3.0)
cases = [
    case("two new players", [NEW] * 2, [1, 2]),
    case("four new players", [NEW] * 4, [1, 2, 3, 4]),
    case("input not in finishing order", [(20, 7), (30, 5), (25, 8), (27, 3)], [3, 1, 4, 2]),
    case("ties between players of different skill", [(30, 4), (22, 6), (27, 2), (18, 8)], [1, 2, 2, 4]),
    case("everyone ties", [(25, 8), (30, 4), (20, 6)], [1, 1, 1]),
    case("strong player wins", [(40, 2)] + [NEW] * 5, [1, 2, 3, 4, 5, 6]),
    case("strong player finishes last", [(40, 2)] + [NEW] * 5, [6, 1, 2, 3, 4, 5]),
    case("very uncertain against very certain", [(25, 0.5), (25, 12)], [2, 1]),
]

players16 = [(rng.uniform(10, 40), rng.uniform(1, 8.5)) for _ in range(16)]
order16 = list(range(1, 17))
rng.shuffle(order16)
cases.append(case("sixteen players of mixed skill", players16, order16))

# A run of games where each result feeds the next, to catch drift that a
# single game would hide.
pool = [NEW] * 8
for g in range(30):
    order = list(range(1, 9))
    rng.shuffle(order)
    c = case(f"chained game {g + 1}", pool, order)
    cases.append(c)
    pool = [(p["mu"], p["sigma"]) for p in c["want"]]

print(json.dumps({"openskill": openskill.__version__, "cases": cases}, indent=1))
