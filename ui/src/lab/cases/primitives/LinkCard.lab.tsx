import { KeyIcon } from "@phosphor-icons/react/Key";
import { WifiSlashIcon } from "@phosphor-icons/react/WifiSlash";

import { Button } from "@components/Button";
import {
  CloudArt,
  InstallerArt,
  MacroArt,
  SshArt,
  TailnetArt,
  VersionArt,
} from "@components/LinkCardArt";
import { LinkCard, LinkCards } from "@components/LinkCard";

import { Case } from "../../Case";

export default function LinkCardLab() {
  return (
    <>
      <Case title="Pair" className="max-w-[608px]">
        <LinkCards>
          <LinkCard
            to="#"
            title="SSH access"
            description="Log in with your public key."
            art={<SshArt />}
          />
          <LinkCard
            to="#"
            title="Install a specific version"
            description="Any release from GitHub, older or newer."
            art={<VersionArt current="0.5.12" />}
          />
        </LinkCards>
      </Case>
      <Case title="Alone, a button" className="max-w-[608px]">
        <LinkCards>
          <LinkCard
            onClick={() => undefined}
            title="Add to JetKVM Cloud"
            description="Sign in, and this JetKVM shows in your devices."
            art={<CloudArt />}
          />
        </LinkCards>
      </Case>
      <Case title="Alone, an external link" className="max-w-[608px]">
        <LinkCards>
          <LinkCard
            href="https://login.tailscale.com"
            title="Log in to Tailscale"
            description="Open the login page."
            art={<TailnetArt />}
            secondary={
              <Button size="XS" theme="blank" text="Use an auth key" LeadingIcon={KeyIcon} />
            }
          />
        </LinkCards>
      </Case>
      <Case title="Alone, loading" className="max-w-[608px]">
        <LinkCards>
          <LinkCard
            onClick={() => undefined}
            loading
            title="Install OS Services"
            description="Mount the installer, run it on the target computer, then allow the fingerprint."
            art={<InstallerArt />}
            secondary={
              <Button
                size="XS"
                theme="blank"
                text="Offline installer"
                LeadingIcon={WifiSlashIcon}
                disabled
              />
            }
          />
        </LinkCards>
      </Case>
      <Case title="Alone, a link" className="max-w-[608px]">
        <LinkCards>
          <LinkCard to="#" title="New macro" description="No macros yet" art={<MacroArt />} />
        </LinkCards>
      </Case>
      <Case title="Without art" className="max-w-[608px]">
        <LinkCards>
          <LinkCard to="#" title="SSH access" description="Log in with your public key." />
          <LinkCard to="#" title="Install a specific version" />
        </LinkCards>
      </Case>
    </>
  );
}
