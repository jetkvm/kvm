import MountPopover from "@components/popovers/MountPopover";
import { m } from "@localizations/messages.js";

import { Case, Flow } from "../../Case";
import { chooseFile, click, fill, find, holdRpc, holdUploads } from "../../play";

const imageUrl = "https://images.example.com/debian/debian-13.1.0-amd64-netinst.iso";
const withMenu = "flex flex-wrap items-start gap-3 pb-32";

const openMenu = async (root: HTMLElement, selector: string) =>
  (await find(root, `${selector} button[aria-haspopup]`)).click();

const typeUrl = (root: HTMLElement) => fill(root, "input[role=combobox]", imageUrl);

export default function VirtualMediaLab() {
  return (
    <Flow>
      <Case title="Images in storage">
        <MountPopover />
      </Case>

      <Case title="No images" scenario="no-images">
        <MountPopover />
      </Case>

      <Case
        title="Mount options for an image"
        className={withMenu}
        play={root => openMenu(root, "li")}
      >
        <MountPopover />
      </Case>

      <Case
        title="Mounting an image"
        play={async root => {
          await holdRpc("mountWithStorage");
          await click(root, m.mount_button_mount(), "li button");
        }}
      >
        <MountPopover />
      </Case>

      <Case
        title="Mount failed"
        scenario="mount-fails"
        play={root => click(root, m.mount_button_mount(), "li button")}
      >
        <MountPopover />
      </Case>

      <Case title="Delete an image" play={root => click(root, m.delete())}>
        <MountPopover />
      </Case>

      <Case
        title="Upload in progress"
        play={async root => {
          holdUploads(11534336);
          await click(root, m.mount_resume_upload());
          await chooseFile(root, "fedora-workstation-42.iso", 2398116864);
        }}
      >
        <MountPopover />
      </Case>

      <Case
        title="Upload failed"
        play={root => chooseFile(root, "ubuntu-24.04.1-live-server-amd64.iso", 2773874688)}
      >
        <MountPopover />
      </Case>

      <Case
        title="Resume with another file"
        play={async root => {
          await click(root, m.mount_resume_upload());
          await chooseFile(root, "fedora-workstation-41.iso", 2297266176);
        }}
      >
        <MountPopover />
      </Case>

      <Case
        title="Popular images"
        className="flex flex-wrap items-start gap-3 pb-60"
        play={async root => {
          const input = await find(root, "input[role=combobox]");
          input.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowDown", bubbles: true }));
        }}
      >
        <MountPopover />
      </Case>

      <Case
        title="Mount options for a URL"
        className={withMenu}
        play={async root => {
          await typeUrl(root);
          await openMenu(root, "section:last-of-type");
        }}
      >
        <MountPopover />
      </Case>

      <Case
        title="Download to JetKVM"
        play={async root => {
          await typeUrl(root);
          await openMenu(root, "section:last-of-type");
          await click(document, m.mount_download_to_storage(), "[role=menuitem]");
        }}
      >
        <MountPopover />
      </Case>

      <Case
        title="URL mount failed"
        scenario="mount-fails"
        play={async root => {
          await typeUrl(root);
          await click(root, m.mount_button_mount(), "section:last-of-type button");
        }}
      >
        <MountPopover />
      </Case>

      <Case title="Mounted from storage" scenario="media-mounted-storage">
        <MountPopover />
      </Case>

      <Case title="Mounted from a URL" scenario="media-mounted-url">
        <MountPopover />
      </Case>

      <Case title="Installer disc mounted" scenario="media-mounted-installer">
        <MountPopover />
      </Case>

      <Case
        title="Unmounting"
        scenario="media-mounted-storage"
        play={async root => {
          await holdRpc("unmountImage");
          await click(root, m.mount_unmount());
        }}
      >
        <MountPopover />
      </Case>

      <Case title="TF card ready" scenario="tf-card-ready">
        <MountPopover />
      </Case>

      <Case title="TF card missing" scenario="tf-card-missing">
        <MountPopover />
      </Case>

      <Case title="TF card not formatted" scenario="tf-card-unformatted">
        <MountPopover />
      </Case>

      <Case
        title="Format the TF card"
        className="flex flex-wrap items-start gap-3 pb-40"
        scenario="tf-card-unformatted"
        play={root => click(root, m.mount_tf_card_format())}
      >
        <MountPopover />
      </Case>

      <Case title="TF card service unavailable" scenario="tf-card-unavailable">
        <MountPopover />
      </Case>
    </Flow>
  );
}
