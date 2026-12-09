import PasteModal from "@components/popovers/PasteModal";
import { useHidStore, useSettingsStore, useVideoStore } from "@hooks/stores";
import { m } from "@localizations/messages.js";

import { Case, Flow } from "../../Case";
import { click, fill } from "../../play";

const typeText = (root: HTMLElement, text: string) => {
  useSettingsStore.setState({ debugMode: false });
  return fill(root, "textarea", text);
};

export default function PasteTextLab() {
  return (
    <Flow>
      <Case title="Empty" play={() => useSettingsStore.setState({ debugMode: false })}>
        <PasteModal />
      </Case>

      <Case
        title="Text to paste"
        play={root => typeText(root, "sudo apt install -y openssh-server")}
      >
        <PasteModal />
      </Case>

      <Case
        title="Characters the layout cannot type"
        play={root => typeText(root, "Price: 45 € · café ✓")}
      >
        <PasteModal />
      </Case>

      <Case
        title="Hidden text"
        play={async root => {
          await typeText(root, "correct-horse-battery-stäple");
          await click(root, m.paste_modal_hide_text());
        }}
      >
        <PasteModal />
      </Case>

      <Case
        title="German layout"
        scenario="keyboard-layout-de"
        play={root => typeText(root, "Grüße aus München")}
      >
        <PasteModal />
      </Case>

      <Case
        title="OS Services clipboard"
        play={async root => {
          useVideoStore
            .getState()
            .setGuestClipboard({ read: true, write: true, primary: false, os: "macos" });
          await typeText(root, "Grüße aus München ✓");
        }}
      >
        <PasteModal />
      </Case>

      <Case
        title="Paste in progress"
        play={async root => {
          await typeText(root, "sudo apt install -y openssh-server");
          useHidStore.getState().setPasteModeEnabled(true);
        }}
      >
        <PasteModal />
      </Case>

      <Case
        title="Delay between keys (debug mode)"
        play={() => useSettingsStore.setState({ debugMode: true })}
      >
        <PasteModal />
      </Case>

      <Case
        title="Delay out of range (debug mode)"
        play={async root => {
          useSettingsStore.setState({ debugMode: true });
          await fill(root, "input[type=number]", "70000");
        }}
      >
        <PasteModal />
      </Case>
    </Flow>
  );
}
