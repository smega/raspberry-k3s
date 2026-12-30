"""python3 -m unittest discover -s pi-temp-led/tests ( no cluster, no GPIO )."""

import datetime
import os
import sys
import types
import unittest

sys.path.insert(0, os.environ.get("APP_DIR", os.path.join(os.path.dirname(__file__), "..", "app")))
# led_temp imports RPi.GPIO at the top; the functions tested here don't use it.
sys.modules.setdefault("RPi", types.ModuleType("RPi"))
sys.modules.setdefault("RPi.GPIO", types.ModuleType("RPi.GPIO"))

import led_temp  # noqa: E402
from node_state import decide  # noqa: E402


def node(ready="True", unschedulable=False, annotations=None, name="kube-slave2", ip="192.168.2.212"):
    return {
        "metadata": {"name": name, "annotations": annotations or {}},
        "spec": {"unschedulable": True} if unschedulable else {},
        "status": {
            "conditions": [{"type": "Ready", "status": ready}],
            "addresses": [{"type": "InternalIP", "address": ip}, {"type": "Hostname", "address": name}],
        },
    }


def alert(name, severity, **labels):
    return {"labels": {"alertname": name, "severity": severity, **labels}}


class Decide(unittest.TestCase):
    def test_fine(self):
        self.assertEqual(decide(node(), [], set()), ("ok", "fine"))

    def test_not_ready_wins_over_everything(self):
        n = node(ready="Unknown", unschedulable=True, annotations={"smega.eu/game-day": "node-crash"})
        self.assertEqual(decide(n, [alert("X", "warning", node="kube-slave2")], {"status-api"}),
                         ("critical", "NotReady"))

    def test_alert_by_node_label(self):
        self.assertEqual(decide(node(), [alert("SDCardVerySlow", "warning", node="kube-slave2")], set()),
                         ("warning", "SDCardVerySlow"))

    def test_alert_by_node_address(self):
        a = alert("NodeDiskIOSaturation", "warning", instance="192.168.2.212:9100")
        self.assertEqual(decide(node(), [a], set())[0], "warning")

    def test_pod_address_and_other_nodes_dont_count(self):
        alerts = [
            alert("KubeJobFailed", "warning", instance="10.42.3.205:8080"),
            alert("SDCardVerySlow", "warning", node="kube-slave1"),
            alert("NodeDiskIOSaturation", "warning", instance="192.168.2.211:9100"),
            alert("StatusCheckerStale", "critical"),
        ]
        self.assertEqual(decide(node(), alerts, set()), ("ok", "fine"))

    def test_critical_beats_warning_in_any_order(self):
        alerts = [alert("A", "warning", node="kube-slave2"), alert("B", "critical", node="kube-slave2"),
                  alert("C", "warning", node="kube-slave2")]
        self.assertEqual(decide(node(), alerts, set()), ("critical", "B"))

    def test_info_and_none_light_nothing(self):
        alerts = [alert("NodeMaintenance", "none", node="kube-slave2"),
                  alert("CPUThrottlingHigh", "info", instance="192.168.2.212:10250")]
        self.assertEqual(decide(node(), alerts, set())[0], "ok")

    def test_game_day_before_cordon(self):
        n = node(unschedulable=True, annotations={"smega.eu/game-day": "drain-test"})
        self.assertEqual(decide(n, [], set()), ("experiment", "game day: drain-test"))

    def test_alert_before_game_day(self):
        n = node(annotations={"smega.eu/game-day": "disk-full"})
        self.assertEqual(decide(n, [alert("NodeFilesystemAlmostOutOfSpace", "warning", node="kube-slave2")], set())[0],
                         "warning")

    def test_canary(self):
        self.assertEqual(decide(node(), [], {"status-web", "status-api"}),
                         ("experiment", "canary: status-api, status-web"))

    def test_cordon(self):
        n = node(unschedulable=True, annotations={"smega.eu/cordoned-by": "node-remediator"})
        self.assertEqual(decide(n, [], set()), ("maintenance", "cordoned by node-remediator"))
        self.assertEqual(decide(node(unschedulable=True), [], set()), ("maintenance", "cordoned by someone"))


class Looks(unittest.TestCase):
    def test_every_state_has_a_look(self):
        for state in ("critical", "warning", "experiment", "maintenance", "ok", "unknown"):
            led_temp.state_duty_cycles(state, 0.0)

    def test_blink(self):
        self.assertEqual(led_temp.state_duty_cycles("critical", 0.2), (100, 0, 0))
        self.assertEqual(led_temp.state_duty_cycles("critical", 0.7), (0, 0, 0))

    def test_pulse_never_goes_dark(self):
        lows = [led_temp.state_duty_cycles("experiment", t / 10)[2] for t in range(31)]
        self.assertGreater(min(lows), 10)
        self.assertAlmostEqual(max(lows), 100, delta=1)

    def test_night(self):
        at = lambda h: datetime.datetime(2026, 12, 3, h, 30, tzinfo=led_temp.UK)  # noqa: E731
        self.assertEqual(led_temp.night_level(at(23)), led_temp.NIGHT_LEVEL)
        self.assertEqual(led_temp.night_level(at(3)), led_temp.NIGHT_LEVEL)
        self.assertEqual(led_temp.night_level(at(7)), 1.0)
        self.assertEqual(led_temp.night_level(at(22)), 1.0)


class Metrics(unittest.TestCase):
    def test_one_hot_state_and_blend(self):
        text = led_temp.metrics_text("warning", 0.25)
        self.assertIn('pi_led_state{state="warning"} 1', text)
        self.assertIn('pi_led_state{state="ok"} 0', text)
        self.assertEqual(text.count("pi_led_state{"), len(led_temp.STATE_LOOKS))
        self.assertIn("pi_led_cpu_blend 0.250", text)
        self.assertTrue(text.endswith("\n"))


if __name__ == "__main__":
    unittest.main()
