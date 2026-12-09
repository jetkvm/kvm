import { Link } from "react-router";
import { Menu, MenuButton, MenuItem, MenuItems } from "@headlessui/react";
import { ArrowRightIcon } from "@phosphor-icons/react/ArrowRight";
import { DotsThreeIcon } from "@phosphor-icons/react/DotsThree";
import { useMemo } from "react";

import DeviceImage from "@assets/jetkvm-device-still.webp";
import { Button, LinkButton } from "@components/Button";
import { FluidHighlight } from "@components/FluidHighlight";
import { cx } from "@/cva.config";
import { m } from "@localizations/messages.js";
import { buildCloudUrl } from "@/utils";

const menuItem =
  "relative block rounded-md px-2 py-1.5 text-[13px] leading-5 font-medium outline-none select-none";

function MoreIcon({ className }: { className?: string }) {
  return <DotsThreeIcon weight="bold" className={cx(className, "size-4")} />;
}

function getRelativeTimeString(date: Date | number, lang = navigator.language): string {
  // Allow dates or times to be passed
  const timeMs = typeof date === "number" ? date : date.getTime();

  // Get the amount of seconds between the given date and now
  const deltaSeconds = Math.round((timeMs - Date.now()) / 1000);

  // Array representing one minute, hour, day, week, month, etc in seconds
  const cutoffs = [60, 3600, 86400, 86400 * 7, 86400 * 30, 86400 * 365, Infinity];

  // Array equivalent to the above but in the string representation of the units
  const units: Intl.RelativeTimeFormatUnit[] = [
    "second",
    "minute",
    "hour",
    "day",
    "week",
    "month",
    "year",
  ];

  // Grab the ideal cutoff unit
  const unitIndex = cutoffs.findIndex(cutoff => cutoff > Math.abs(deltaSeconds));

  // Get the divisor to divide from the seconds. E.g. if our unit is "day" our divisor
  // is one day in seconds, so we can divide our seconds by this to get the # of days
  const divisor = unitIndex ? cutoffs[unitIndex - 1] : 1;

  // Intl.RelativeTimeFormat do its magic
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: "auto" });
  return rtf.format(Math.floor(deltaSeconds / divisor), units[unitIndex]);
}

export default function KvmCard({
  title,
  id,
  online,
  lastSeen,
  appVersion,
}: {
  title: string;
  id: string;
  online: boolean;
  lastSeen: Date | null;
  appVersion?: string;
}) {
  const kvmUrl = useMemo(() => buildCloudUrl(id, appVersion), [id, appVersion]);
  const status = online
    ? m.online()
    : lastSeen
      ? m.last_online({ time: getRelativeTimeString(lastSeen) })
      : m.never_seen_online();

  return (
    <div className="flex flex-col justify-between gap-4 rounded-xl bg-surface p-4">
      <div className="flex items-start gap-3">
        <span className="grid size-10 shrink-0 place-items-center rounded-[10px] bg-column">
          <img
            src={DeviceImage}
            alt=""
            className={cx("size-9 object-contain transition", !online && "opacity-50 grayscale")}
          />
        </span>
        <div className="min-w-0 flex-1">
          <div className="line-clamp-2 text-[15px] leading-5 font-semibold break-words text-ink">
            {title}
          </div>
          <div className="mt-0.5 flex items-center gap-1.5 text-[13px] leading-5 text-ink-muted">
            <span
              className={cx(
                "size-1.5 shrink-0 rounded-full",
                online ? "bg-green-500" : "bg-ink-faint",
              )}
            />
            <span className="truncate">{status}</span>
          </div>
        </div>
        <Menu>
          <MenuButton as={Button} theme="blank" size="XS" LeadingIcon={MoreIcon} />
          <MenuItems
            anchor={{ to: "bottom end", gap: 4, padding: 8 }}
            transition
            className={cx(
              "z-50 w-48 origin-top-right rounded-xl bg-column p-1 shadow-panel outline-none",
              "data-[anchor^=top]:origin-bottom-right",
              "transition-[opacity,scale] duration-150 ease-[cubic-bezier(0.23,1,0.32,1)]",
              "data-closed:scale-[0.97] data-closed:opacity-0",
              "data-leave:duration-100 data-leave:ease-out data-leave:data-closed:scale-100",
              "motion-reduce:transition-none",
            )}
          >
            <FluidHighlight />
            <MenuItem>
              <Link to={`./${id}/rename`} className={cx(menuItem, "text-ink")}>
                {m.rename_device()}
              </Link>
            </MenuItem>
            <MenuItem>
              <Link to={`./${id}/deregister`} className={cx(menuItem, "text-danger-ink")}>
                {m.deregister_from_cloud()}
              </Link>
            </MenuItem>
          </MenuItems>
        </Menu>
      </div>
      {online ? (
        <LinkButton
          size="SM"
          theme="primary"
          fullWidth
          text={m.connect_to_kvm()}
          TrailingIcon={ArrowRightIcon}
          textAlign="center"
          reloadDocument
          target="_self"
          to={kvmUrl}
        />
      ) : (
        <LinkButton
          size="SM"
          theme="light"
          fullWidth
          text={m.troubleshoot_connection()}
          textAlign="center"
          target="_blank"
          to="https://jetkvm.com/docs/networking/remote-access"
        />
      )}
    </div>
  );
}
