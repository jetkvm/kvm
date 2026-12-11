import Carbon
import Foundation

let ansiKeyboardType: UInt32 = 40

let virtualKeys: [(String, UInt16)] = [
  ("Backquote", 0x32), ("Digit1", 0x12), ("Digit2", 0x13), ("Digit3", 0x14), ("Digit4", 0x15), ("Digit5", 0x17),
  ("Digit6", 0x16), ("Digit7", 0x1A), ("Digit8", 0x1C), ("Digit9", 0x19), ("Digit0", 0x1D), ("Minus", 0x1B),
  ("Equal", 0x18), ("Yen", 0x5D),
  ("KeyQ", 0x0C), ("KeyW", 0x0D), ("KeyE", 0x0E), ("KeyR", 0x0F), ("KeyT", 0x11), ("KeyY", 0x10), ("KeyU", 0x20),
  ("KeyI", 0x22), ("KeyO", 0x1F), ("KeyP", 0x23), ("BracketLeft", 0x21), ("BracketRight", 0x1E), ("Backslash", 0x2A),
  ("KeyA", 0x00), ("KeyS", 0x01), ("KeyD", 0x02), ("KeyF", 0x03), ("KeyG", 0x05), ("KeyH", 0x04), ("KeyJ", 0x26),
  ("KeyK", 0x28), ("KeyL", 0x25), ("Semicolon", 0x29), ("Quote", 0x27),
  ("IntlBackslash", 0x0A), ("KeyZ", 0x06), ("KeyX", 0x07), ("KeyC", 0x08), ("KeyV", 0x09), ("KeyB", 0x0B),
  ("KeyN", 0x2D), ("KeyM", 0x2E), ("Comma", 0x2B), ("Period", 0x2F), ("Slash", 0x2C), ("KeyRO", 0x5E),
  ("Space", 0x31),
]
let layerModifiers: [UInt32] = [0x00, 0x02, 0x08, 0x0A]

func layoutData(_ id: String) -> Data? {
  let props = [kTISPropertyInputSourceID as String: "com.apple.keylayout." + id] as CFDictionary
  guard let list = TISCreateInputSourceList(props, true)?.takeRetainedValue() as? [TISInputSource],
    let source = list.first,
    let pointer = TISGetInputSourceProperty(source, kTISPropertyUnicodeKeyLayoutData)
  else { return nil }
  return Unmanaged<CFData>.fromOpaque(pointer).takeUnretainedValue() as Data
}

func translate(_ layout: UnsafePointer<UCKeyboardLayout>, _ code: UInt16, _ layer: Int, _ state: inout UInt32) -> String {
  var chars = [UniChar](repeating: 0, count: 8)
  var length = 0
  let status = UCKeyTranslate(
    layout, code, UInt16(kUCKeyActionDown), layerModifiers[layer], ansiKeyboardType, 0, &state, chars.count, &length,
    &chars)
  if status != noErr { return "" }
  return String(utf16CodeUnits: chars, count: length).precomposedStringWithCanonicalMapping
}

func printable(_ text: String) -> Bool {
  guard text.count == 1, let scalar = text.unicodeScalars.first else { return false }
  return text.unicodeScalars.count == 1 && scalar.value >= 0x20 && scalar.value != 0x7F
}

func read(_ layout: UnsafePointer<UCKeyboardLayout>) -> [String: Any] {
  var keys: [String: [String]] = [:]
  var dead: [String: [Int]] = [:]
  var deadStrokes: [(String, UInt16, Int)] = []
  for (name, code) in virtualKeys {
    var legends = [String](repeating: "", count: 4)
    for layer in 0..<4 {
      var state: UInt32 = 0
      let text = translate(layout, code, layer, &state)
      if text.isEmpty && state != 0 {
        var space = state
        var legend = translate(layout, 0x31, 0, &space)
        if legend.count == 2 && legend.hasSuffix(" ") { legend = String(legend.prefix(1)) }
        guard printable(legend) else { continue }
        legends[layer] = legend
        dead[name, default: []].append(layer)
        deadStrokes.append((name, code, layer))
      } else if printable(text) {
        legends[layer] = text
      }
    }
    while legends.last == "" { legends.removeLast() }
    if !legends.isEmpty { keys[name] = legends }
  }
  var pairs: [String: [String: String]] = [:]
  for (deadName, deadCode, deadLayer) in deadStrokes {
    var table: [String: String] = [:]
    for (name, code) in virtualKeys {
      for layer in 0..<4 {
        var state: UInt32 = 0
        _ = translate(layout, deadCode, deadLayer, &state)
        let text = translate(layout, code, layer, &state)
        if printable(text) { table["\(name)|\(layer)"] = text }
      }
    }
    pairs["\(deadName)|\(deadLayer)"] = table
  }
  return ["keys": keys, "dead": dead, "pairs": pairs]
}

var layouts: [String: Any] = [:]
for id in CommandLine.arguments.dropFirst() {
  guard let data = layoutData(id) else {
    FileHandle.standardError.write("no keyboard layout \(id)\n".data(using: .utf8)!)
    exit(1)
  }
  data.withUnsafeBytes { (raw: UnsafeRawBufferPointer) in
    layouts[id] = read(raw.bindMemory(to: UCKeyboardLayout.self).baseAddress!)
  }
}
let version = ProcessInfo.processInfo.operatingSystemVersion
let source = "macOS \(version.majorVersion).\(version.minorVersion).\(version.patchVersion)"
let json = try! JSONSerialization.data(
  withJSONObject: ["source": source, "layouts": layouts], options: [.sortedKeys, .prettyPrinted, .withoutEscapingSlashes])
FileHandle.standardOutput.write(json)
FileHandle.standardOutput.write("\n".data(using: .utf8)!)
