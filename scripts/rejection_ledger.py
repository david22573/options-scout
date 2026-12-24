"""Project already published Phase C metrics without loading market data."""
import hashlib
import json
from pathlib import Path

docs = Path(__file__).resolve().parents[1] / "docs"
results = json.loads((docs / "directional_research_results.json").read_text())
digest = hashlib.sha256((docs / "DIRECTIONAL_RESEARCH_PROTOCOL.md").read_bytes()).hexdigest()
assert digest == results["protocol_sha256"] and results["research_candidates"] == []
bh = {(v["model"], v["horizon_sessions"]): v for v in results["multiple_testing"]}
rows = []
for horizon in results["horizons"]:
    h = horizon["horizon_sessions"]
    for model in horizon["models"]:
        if not model["hypothesis"]:
            continue
        name = model["model"]
        oos = model["walk_forward_oos"]
        test = bh.pop((name, h))
        diff = oos["date_clustered_brier_diff_vs_unconditional"]
        skill = "brier_skill_vs_unconditional"
        assert oos[skill] == test["brier_skill"] < 0 and diff["p_value"] == test["p_value"]
        rows.append(dict(model=name, horizon_sessions=h, status="rejected",
                         oos_brier_skill=oos[skill], holdout_brier_skill=model["holdout"][skill],
                         oos_date_clustered_brier_difference=diff, bh_q=test["q_value"],
                         protocol_sha256=digest))
assert not bh and len(rows) == 15
print(json.dumps(dict(source="docs/directional_research_results.json", protocol_sha256=digest,
                      holdout_consumed=True, retuning_allowed=False,
                      decision="All OOS skills negative vs B0. Do not retune on this consumed holdout. Require a frozen protocol and genuinely independent data for new validation.",
                      tests=rows), indent=2))
