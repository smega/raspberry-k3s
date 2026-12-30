#!/usr/bin/env python3
"""CPU-load (or temperature) to RGB LED driver, plus a node-state LED.

Reads this node's own CPU load (default) or CPU temperature and drives an
RGB LED on GPIO (BCM pins, default 12/16/20) through a blue (idle/cold) ->
red (busy/hot) gradient via software PWM. Originally a bash/Python experiment from ~2018-2019 on the
same 4-Pi cluster - rewritten to run as a Kubernetes DaemonSet, one instance
per node, each driving its own physically-attached LED.

A second RGB LED (BCM 18/23/24, header pins 12-18: the same R, GND, G, B
order as the first one's pins 32-38, ten pins further up) shows what the
cluster thinks of this node: see node_state.py and STATE_LOOKS below.
"""

import datetime
import http.server
import math
import os
import signal
import threading
import time
import zoneinfo

import RPi.GPIO as GPIO

import node_state

RED_PIN = int(os.environ.get("LED_RED_PIN", "12"))
GREEN_PIN = int(os.environ.get("LED_GREEN_PIN", "16"))
BLUE_PIN = int(os.environ.get("LED_BLUE_PIN", "20"))

STATE_RED_PIN = int(os.environ.get("STATE_LED_RED_PIN", "18"))
STATE_GREEN_PIN = int(os.environ.get("STATE_LED_GREEN_PIN", "23"))
STATE_BLUE_PIN = int(os.environ.get("STATE_LED_BLUE_PIN", "24"))
STATE_LED = os.environ.get("STATE_LED", "1") == "1"

# The state LED's colour per node_state state, and how it moves:
# "steady", "blink" ( 1 Hz ) or "pulse" ( a slow 3 s breath ).
STATE_LOOKS = {
    "critical": ((100, 0, 0), "blink"),
    "warning": ((100, 30, 0), "steady"),    # amber
    "experiment": ((60, 0, 100), "pulse"),  # purple: game day or canary
    "maintenance": ((0, 0, 100), "steady"),
    "ok": ((0, 8, 0), "steady"),            # dim green
    "unknown": ((4, 4, 4), "steady"),       # dim white: no answer from the cluster
}

# What both LEDs show, for Prometheus ( the status page draws the same two
# dots ): METRICS_PORT, 0 turns it off. Only the state name and the blend,
# never the reason ( it can name an alert or a canary ).
METRICS_PORT = int(os.environ.get("METRICS_PORT", "9105"))

# Both LEDs at NIGHT_LEVEL of their brightness between these UK hours.
NIGHT_FROM = int(os.environ.get("LED_NIGHT_FROM", "23"))
NIGHT_TO = int(os.environ.get("LED_NIGHT_TO", "7"))
NIGHT_LEVEL = float(os.environ.get("LED_NIGHT_LEVEL", "0.15"))
UK = zoneinfo.ZoneInfo("Europe/London")

# The loop runs at this rate for the blink and the pulse; the CPU reading
# still happens every POLL_SECONDS.
TICK_SECONDS = 0.1

# What the color follows: "load" (CPU utilisation, default) or "temp".
SOURCE = os.environ.get("LED_SOURCE", "load")

TEMP_MIN_C = float(os.environ.get("LED_TEMP_MIN_C", "35"))  # full blue at/below this
TEMP_MAX_C = float(os.environ.get("LED_TEMP_MAX_C", "75"))  # full red at/above this

# A Pi in this cluster idles at 1-10% CPU with short spikes to 20-30%, so a
# linear 0-100% scale would keep the LED blue almost all the time. "sqrt"
# stretches the low end (4% -> 20% red, 25% -> 50%, only 100% is full red);
# "linear" is available for busier machines.
LOAD_CURVE = os.environ.get("LED_LOAD_CURVE", "sqrt")

# Exponential smoothing of the load reading, 0..1: higher follows changes
# faster, lower is calmer. Keeps per-second noise from turning into flicker.
LOAD_SMOOTHING = float(os.environ.get("LED_LOAD_SMOOTHING", "0.35"))
PWM_FREQ_HZ = int(os.environ.get("LED_PWM_FREQ_HZ", "100"))
POLL_SECONDS = float(os.environ.get("LED_POLL_SECONDS", "1"))

# On every (re)start, step through each color alone so a human watching
# the physical LED can confirm it's wired to the pin the logs claim -
# catches a swapped wire that a temperature-driven gradient would hide.
# 0 disables it.
SELFTEST_SECONDS = float(os.environ.get("LED_SELFTEST_SECONDS", "3"))

# Common-anode RGB LEDs sink current instead of sourcing it: a "duty cycle"
# of 100 (fully on, common-cathode) needs to be sent as 0 (fully on, common-
# anode) instead. Set LED_COMMON_ANODE=1 if that's how yours is wired.
COMMON_ANODE = os.environ.get("LED_COMMON_ANODE", "0") == "1"

THERMAL_ZONE = "/sys/class/thermal/thermal_zone0/temp"

# /proc/stat inside the container is the host's, so this is whole-node load.
PROC_STAT = "/proc/stat"


def read_cpu_temp_c():
    with open(THERMAL_ZONE) as f:
        return int(f.read().strip()) / 1000.0


def read_cpu_times():
    """Returns (total, idle) jiffies across all CPUs; idle includes iowait."""
    with open(PROC_STAT) as f:
        fields = [int(x) for x in f.readline().split()[1:]]
    return sum(fields), fields[3] + fields[4]


class LoadMeter:
    """CPU utilisation (0..1) since the previous call, smoothed."""

    def __init__(self):
        self.prev = read_cpu_times()
        self.smoothed = None

    def read(self):
        total, idle = read_cpu_times()
        d_total, d_idle = total - self.prev[0], idle - self.prev[1]
        self.prev = (total, idle)
        load = 1.0 - d_idle / d_total if d_total > 0 else 0.0
        load = max(0.0, min(1.0, load))
        if self.smoothed is None:
            self.smoothed = load
        else:
            self.smoothed += LOAD_SMOOTHING * (load - self.smoothed)
        return self.smoothed


def load_to_frac(load):
    return load ** 0.5 if LOAD_CURVE == "sqrt" else load


def temp_to_frac(temp_c):
    span = TEMP_MAX_C - TEMP_MIN_C
    frac = (temp_c - TEMP_MIN_C) / span if span else 0.0
    return max(0.0, min(1.0, frac))


def night_level(now=None):
    hour = (now or datetime.datetime.now(UK)).hour
    at_night = hour >= NIGHT_FROM or hour < NIGHT_TO if NIGHT_FROM > NIGHT_TO else NIGHT_FROM <= hour < NIGHT_TO
    return NIGHT_LEVEL if at_night else 1.0


def state_duty_cycles(state, t):
    """The state LED's ( red, green, blue ) at time t ( seconds )."""
    (red, green, blue), motion = STATE_LOOKS[state]
    if motion == "blink":
        level = 1.0 if t % 1.0 < 0.5 else 0.0
    elif motion == "pulse":
        level = 0.15 + 0.85 * (0.5 - 0.5 * math.cos(2 * math.pi * t / 3.0))
    else:
        level = 1.0
    return red * level, green * level, blue * level


def frac_to_duty_cycles(frac):
    """0 -> full blue, 1 -> full red; no green, a straight two-color blend."""
    red = frac * 100
    blue = (1.0 - frac) * 100
    green = 0.0
    return red, green, blue


class RGBLed:
    """Three software-PWM pins; set() takes common-cathode duty cycles."""

    def __init__(self, red_pin, green_pin, blue_pin):
        self.pins = (red_pin, green_pin, blue_pin)
        self.pwms = []
        for pin in self.pins:
            GPIO.setup(pin, GPIO.OUT)
            pwm = GPIO.PWM(pin, PWM_FREQ_HZ)
            pwm.start(100 if COMMON_ANODE else 0)
            self.pwms.append(pwm)
        self.last = None

    def set(self, red, green, blue, level=1.0):
        duties = tuple(round(d * level, 1) for d in (red, green, blue))
        if duties == self.last:  # most ticks change nothing
            return
        self.last = duties
        for pwm, duty in zip(self.pwms, duties):
            pwm.ChangeDutyCycle(100 - duty if COMMON_ANODE else duty)

    def stop(self):
        for pwm in self.pwms:
            pwm.stop()


def metrics_text(state, cpu_frac):
    """Prometheus text: the state LED one-hot over every state ( so a
    change shows as 0/1, not as a series that vanishes ), and the CPU LED's
    blue -> red blend, 0..1."""
    lines = ["# HELP pi_led_state What the node-state LED shows, one series per state, 1 for the current one.",
             "# TYPE pi_led_state gauge"]
    lines += [f'pi_led_state{{state="{s}"}} {1 if s == state else 0}' for s in STATE_LOOKS]
    lines += ["# HELP pi_led_cpu_blend The CPU LED's blend, 0 = full blue ( idle ), 1 = full red.",
              "# TYPE pi_led_cpu_blend gauge",
              f"pi_led_cpu_blend {cpu_frac:.3f}"]
    return "\n".join(lines) + "\n"


def serve_metrics(port, snapshot):
    """/metrics in a daemon thread; snapshot() returns ( state, cpu_frac )."""

    class Handler(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path != "/metrics":
                self.send_error(404)
                return
            body = metrics_text(*snapshot()).encode()
            self.send_response(200)
            self.send_header("Content-Type", "text/plain; version=0.0.4")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *args):  # one scrape a minute is not news
            pass

    server = http.server.ThreadingHTTPServer(("", port), Handler)
    threading.Thread(target=server.serve_forever, daemon=True).start()


def main():
    GPIO.setmode(GPIO.BCM)
    GPIO.setwarnings(False)
    leds = [RGBLed(RED_PIN, GREEN_PIN, BLUE_PIN)]
    if STATE_LED:
        leds.append(RGBLed(STATE_RED_PIN, STATE_GREEN_PIN, STATE_BLUE_PIN))
    cpu_led = leds[0]
    state_led = leds[1] if STATE_LED else None

    def shutdown(signum, frame):
        for led in leds:
            led.stop()
        GPIO.cleanup()
        # Not sys.exit: at interpreter exit each PWM's __del__ calls stop()
        # again on the chip cleanup() just closed, and logs a TypeError
        # traceback on every pod shutdown.
        os._exit(0)

    signal.signal(signal.SIGTERM, shutdown)
    signal.signal(signal.SIGINT, shutdown)

    node = os.environ.get("NODE_NAME", "unknown-node")

    def log(msg):
        print(f"[{node}] {msg}", flush=True)

    if SOURCE == "temp":
        log(f"watching {THERMAL_ZONE}, {TEMP_MIN_C}C=blue .. {TEMP_MAX_C}C=red")
    else:
        log(f"watching CPU load, curve={LOAD_CURVE} smoothing={LOAD_SMOOTHING}, idle=blue .. 100%=red")

    # Both LEDs step through the colours together, so one look checks both.
    if SELFTEST_SECONDS > 0:
        for label, index in [("RED", 0), ("GREEN", 1), ("BLUE", 2), ("OFF", None)]:
            pins = " ".join(f"pin={led.pins[index]}" for led in leds) if index is not None else "-"
            log(f"selftest: {label} {pins}")
            duties = [100 if i == index else 0 for i in range(3)]
            for led in leds:
                led.set(*duties)
            time.sleep(SELFTEST_SECONDS)

    watcher = None
    if STATE_LED:
        log(f"state LED on pins {STATE_RED_PIN}/{STATE_GREEN_PIN}/{STATE_BLUE_PIN}")
        watcher = node_state.NodeStateWatcher(node, log)
        watcher.start()

    meter = LoadMeter() if SOURCE != "temp" else None
    cpu_duties = (0, 0, 100)
    current = {"frac": 0.0}
    if METRICS_PORT:
        serve_metrics(METRICS_PORT, lambda: (watcher.current()[0] if watcher else "unknown", current["frac"]))
        log(f"metrics on :{METRICS_PORT}/metrics")
    next_reading = time.monotonic() + POLL_SECONDS
    while True:
        time.sleep(TICK_SECONDS)
        now = time.monotonic()
        level = night_level()
        if now >= next_reading:
            next_reading += POLL_SECONDS
            if meter:
                load = meter.read()
                frac = load_to_frac(load)
                reading = f"load={load * 100:.0f}%"
            else:
                temp_c = read_cpu_temp_c()
                frac = temp_to_frac(temp_c)
                reading = f"cpu={temp_c:.1f}C"
            cpu_duties = frac_to_duty_cycles(frac)
            current["frac"] = frac
            red, green, blue = cpu_duties
            log(f"{reading} red={red:.0f} green={green:.0f} blue={blue:.0f}")
        cpu_led.set(*cpu_duties, level=level)
        if state_led:
            state_led.set(*state_duty_cycles(watcher.current()[0], now), level=level)


if __name__ == "__main__":
    main()
