"""Synthetic arithmetic unit tests only. No writes to the real review template."""
import unittest
from evaluate import ROOT, COLUMNS, budget, evaluate, load_pairs


def example(sid, arm, pair="p", minutes="180", extra="0"):
    row = dict.fromkeys(COLUMNS, "0")
    row.update(服务代号=sid, 独立使用方代号="team-"+sid, 组别=arm, 同类任务="unit",
               配对编号=pair, 月均同类次数="4", 兑现比例=".5", B任务编号=pair+"-B", T任务编号=pair+"-T",
               两侧同标准通过="是", 确认采用="是", 复核人代号="R", 证据索引="only-for-testing",
               B实现分钟=minutes, T实现分钟="40", T复核分钟="10", T误报数="1",
               T误报分诊分钟="10", T每次额外费用元=extra)
    return row


class TestEconomics(unittest.TestCase):
    def test_empty(self):
        self.assertEqual(evaluate([])["判定"], "无法认定")
        with (ROOT/"paired.csv").open(encoding="utf-8-sig") as f:
            self.assertEqual(f.readline().strip().split(","), COLUMNS)

    def test_budget(self):
        for n, cost in [(2,347000), (5,362000), (10,387000)]:
            self.assertAlmostEqual(budget(n)["增量元"], cost)
            self.assertAlmostEqual(budget(n, credit=0)["增量元"], cost+25000)
            self.assertAlmostEqual(budget(n, sunk=True)["增量元"], cost-25000)
            self.assertAlmostEqual(budget(n, sunk=True, credit=0)["增量元"], cost)
            self.assertEqual(budget(n, sunk=True)["完整使用月"], 34)
        self.assertAlmostEqual(budget(10, pilot=8, credit=5)["增量元"], 394500)
        self.assertAlmostEqual(budget(5)["每服务每使用月需兑现小时"], 6.81412, places=5)
        self.assertAlmostEqual(budget(10)["每服务每使用月需兑现小时"], 3.64235, places=5)

    def test_aggregate(self):
        a, b, c = example("a","调参"), example("a","调参","q"), example("b","留出",extra="2")
        c["接入额外延迟月数"]="3"
        result = evaluate([a,b,c])
        self.assertEqual(result["合计服务月"], 65)
        self.assertEqual(result["逐服务"][0]["月净兑现小时"], 4)
        self.assertEqual(result["逐服务"][0]["T样本误报数"], 2)
        self.assertAlmostEqual(result["净额元"], (4*312.5)*65-8*31-347000)

    def test_extra_cost_kept(self):
        a, b = example("a","调参",minutes="30"), example("b","留出")
        a["兑现比例"]="0"
        self.assertAlmostEqual(evaluate([a,b])["逐服务"][0]["月净兑现小时"], -2)

    def test_reject_invalid(self):
        a, b = example("a","调参"), example("b","留出")
        for key,v in [("兑现比例","1.1"), ("复核人代号",""), ("月均同类次数","nan"),
                      ("T任务编号","p-B"), ("确认采用","否"), ("T误报数","0"),
                      ("独立使用方代号","team-a")]:
            with self.assertRaises(ValueError):
                evaluate([a,{**b,key:v}])
        with self.assertRaises(ValueError):
            evaluate([a,a,b])
        with self.assertRaises(ValueError):
            evaluate([a])
        with self.assertRaises(ValueError):
            budget(2, pilot=8, credit=10)
        with self.assertRaises(ValueError):
            budget(10, capacity=1)


if __name__ == "__main__":
    unittest.main()
