interface LayoutFile {
  name: string;
  template: string;
  keys: Record<string, string[]>;
  dead?: Record<string, string[]>;
  compose?: Record<string, Record<string, string>>;
  prefer?: Record<string, string>;
}

interface Stroke {
  key: string;
  modifiers?: string[];
}

const files = import.meta.glob<LayoutFile>("../../../../internal/keyboard/layouts/*.json", {
  eager: true,
  import: "default",
});

const layerModifiers = [undefined, ["ShiftLeft"], ["AltRight"], ["ShiftLeft", "AltRight"]];
const isLetter = (key: string) => /^Key[A-Z]$/.test(key);

function chars(file: LayoutFile) {
  const table: Record<string, Stroke[]> = {
    "\n": [{ key: "Enter" }],
    "\t": [{ key: "Tab" }],
    "\b": [{ key: "Backspace" }],
  };
  const keys = Object.keys(file.keys).sort((a, b) => Number(isLetter(b)) - Number(isLetter(a)));
  const deadStrokes: [string, Stroke][] = [];

  layerModifiers.forEach((modifiers, layer) => {
    for (const key of keys) {
      const legend = file.keys[key][layer];
      if (!legend) continue;
      const stroke = { key, modifiers };
      if (file.dead?.[key]?.includes(legend)) deadStrokes.push([legend, stroke]);
      else if ((file.prefer?.[legend] ?? key) === key) table[legend] ??= [stroke];
    }
  });

  for (const [legend, stroke] of deadStrokes) {
    for (const [base, result] of Object.entries(file.compose?.[legend] ?? {}).sort(([a], [b]) =>
      a < b ? -1 : 1,
    )) {
      if (table[base]?.length === 1) table[result] ??= [stroke, table[base][0]];
    }
  }
  return table;
}

export function keyboardLayout(id: string) {
  const entry = Object.entries(files).find(([path]) => path.endsWith(`/${id}.json`));
  if (!entry) throw new Error(`unknown keyboard layout "${id}"`);
  const file = entry[1];
  return {
    id,
    name: file.name,
    template: file.template,
    keys: file.keys,
    dead: file.dead,
    chars: chars(file),
  };
}
