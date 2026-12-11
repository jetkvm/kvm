import ctypes
import json
import os
import sys
import unicodedata

xkb = ctypes.CDLL("libxkbcommon.so.0")
P = ctypes.c_void_p


class Names(ctypes.Structure):
    _fields_ = [(n, ctypes.c_char_p) for n in ("rules", "model", "layout", "variant", "options")]


xkb.xkb_context_new.restype = P
xkb.xkb_keymap_new_from_names.restype = P
xkb.xkb_keymap_new_from_names.argtypes = [P, ctypes.POINTER(Names), ctypes.c_int]
xkb.xkb_keymap_unref.argtypes = [P]
xkb.xkb_state_new.restype = P
xkb.xkb_state_new.argtypes = [P]
xkb.xkb_state_unref.argtypes = [P]
xkb.xkb_state_update_key.argtypes = [P, ctypes.c_uint32, ctypes.c_int]
xkb.xkb_state_key_get_one_sym.argtypes = [P, ctypes.c_uint32]
xkb.xkb_state_key_get_one_sym.restype = ctypes.c_uint32
xkb.xkb_state_key_get_utf8.argtypes = [P, ctypes.c_uint32, ctypes.c_char_p, ctypes.c_size_t]
xkb.xkb_keysym_get_name.argtypes = [ctypes.c_uint32, ctypes.c_char_p, ctypes.c_size_t]
xkb.xkb_compose_table_new_from_locale.restype = P
xkb.xkb_compose_table_new_from_locale.argtypes = [P, ctypes.c_char_p, ctypes.c_int]
xkb.xkb_compose_state_new.restype = P
xkb.xkb_compose_state_new.argtypes = [P, ctypes.c_int]
xkb.xkb_compose_state_unref.argtypes = [P]
xkb.xkb_compose_state_feed.argtypes = [P, ctypes.c_uint32]
xkb.xkb_compose_state_get_status.argtypes = [P]
xkb.xkb_compose_state_get_utf8.argtypes = [P, ctypes.c_char_p, ctypes.c_size_t]

COMPOSING, COMPOSED = 1, 2
LEVEL3_SHIFT = 0xFE03
SHIFT, ALTGR = 42, 100

EVDEV = {
    "Backquote": 41, "Digit1": 2, "Digit2": 3, "Digit3": 4, "Digit4": 5, "Digit5": 6, "Digit6": 7, "Digit7": 8,
    "Digit8": 9, "Digit9": 10, "Digit0": 11, "Minus": 12, "Equal": 13, "Yen": 124,
    "KeyQ": 16, "KeyW": 17, "KeyE": 18, "KeyR": 19, "KeyT": 20, "KeyY": 21, "KeyU": 22, "KeyI": 23, "KeyO": 24,
    "KeyP": 25, "BracketLeft": 26, "BracketRight": 27, "Backslash": 43,
    "KeyA": 30, "KeyS": 31, "KeyD": 32, "KeyF": 33, "KeyG": 34, "KeyH": 35, "KeyJ": 36, "KeyK": 37, "KeyL": 38,
    "Semicolon": 39, "Quote": 40,
    "IntlBackslash": 86, "KeyZ": 44, "KeyX": 45, "KeyC": 46, "KeyV": 47, "KeyB": 48, "KeyN": 49, "KeyM": 50,
    "Comma": 51, "Period": 52, "Slash": 53, "KeyRO": 89, "Space": 57,
}

DEAD_LEGENDS = {
    "dead_grave": "`", "dead_acute": "´", "dead_circumflex": "^", "dead_tilde": "~", "dead_macron": "¯",
    "dead_breve": "˘", "dead_abovedot": "˙", "dead_diaeresis": "¨", "dead_abovering": "˚", "dead_doubleacute": "˝",
    "dead_caron": "ˇ", "dead_cedilla": "¸", "dead_ogonek": "˛", "dead_currency": "¤",
}

for name in ("XCOMPOSEFILE", "XDG_CONFIG_HOME", "HOME"):
    os.environ.pop(name, None)

ctx = xkb.xkb_context_new(0)
compose_table = xkb.xkb_compose_table_new_from_locale(ctx, b"en_US.UTF-8", 0)
if not compose_table:
    sys.exit("no compose table for en_US.UTF-8")


def nfc(text):
    return unicodedata.normalize("NFC", text)


def press(keymap, strokes):
    state = xkb.xkb_state_new(keymap)
    compose = xkb.xkb_compose_state_new(compose_table, 0)
    buf = ctypes.create_string_buffer(64)
    out, status, sym = "", 0, 0
    for key, layer in strokes:
        held = ([SHIFT + 8] if layer & 1 else []) + ([ALTGR + 8] if layer & 2 else [])
        for code in held:
            xkb.xkb_state_update_key(state, code, 1)
        code = EVDEV[key] + 8
        sym = xkb.xkb_state_key_get_one_sym(state, code)
        xkb.xkb_compose_state_feed(compose, sym)
        status = xkb.xkb_compose_state_get_status(compose)
        if status == COMPOSED:
            xkb.xkb_compose_state_get_utf8(compose, buf, 64)
            out = buf.value.decode()
        elif status != COMPOSING:
            xkb.xkb_state_key_get_utf8(state, code, buf, 64)
            out = buf.value.decode()
        else:
            out = ""
        for code in held:
            xkb.xkb_state_update_key(state, code, 0)
    xkb.xkb_state_unref(state)
    xkb.xkb_compose_state_unref(compose)
    return nfc(out), status, sym


def sym_name(sym):
    buf = ctypes.create_string_buffer(64)
    xkb.xkb_keysym_get_name(sym, buf, 64)
    return buf.value.decode()


def printable(text):
    return len(text) == 1 and text >= " " and text != "\x7f"


def read(spec):
    layout, _, variant = spec.partition(":")
    names = Names(b"evdev", b"pc105", layout.encode(), variant.encode(), b"")
    keymap = xkb.xkb_keymap_new_from_names(ctx, ctypes.byref(names), 0)
    if not keymap:
        sys.exit(f"no keymap for {spec}")
    state = xkb.xkb_state_new(keymap)
    level3 = xkb.xkb_state_key_get_one_sym(state, ALTGR + 8) == LEVEL3_SHIFT
    xkb.xkb_state_unref(state)
    layers = range(4) if level3 else range(2)

    keys, dead, pairs = {}, {}, {}
    for key in EVDEV:
        legends = [""] * 4
        for layer in layers:
            out, status, sym = press(keymap, [(key, layer)])
            if status == COMPOSING:
                legend = DEAD_LEGENDS.get(sym_name(sym), "")
                if not legend:
                    continue
                legends[layer] = legend
                dead.setdefault(key, []).append(layer)
            elif printable(out):
                legends[layer] = out
        while legends and legends[-1] == "":
            legends.pop()
        if legends:
            keys[key] = legends
    for key, dead_layers in dead.items():
        for layer in dead_layers:
            table = {}
            for base in EVDEV:
                for base_layer in layers:
                    out, status, _ = press(keymap, [(key, layer), (base, base_layer)])
                    if status == COMPOSED and printable(out):
                        table[f"{base}|{base_layer}"] = out
            pairs[f"{key}|{layer}"] = table
    xkb.xkb_keymap_unref(keymap)
    return {"keys": keys, "dead": dead, "pairs": pairs}


def version():
    for line in open("/usr/share/pkgconfig/xkeyboard-config.pc"):
        if line.startswith("Version:"):
            return line.split(":", 1)[1].strip()
    sys.exit("no xkeyboard-config version")


result = {"source": f"xkeyboard-config {version()}", "layouts": {spec: read(spec) for spec in sys.argv[1:]}}
json.dump(result, sys.stdout, ensure_ascii=False, sort_keys=True, indent=1)
sys.stdout.write("\n")
