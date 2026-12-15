import { useNavigate } from "react-router";
import { DevicesIcon } from "@solar-icons/react/linear/devices";
import { Logout2Icon } from "@solar-icons/react/linear/logout-2";
import { UserCircleIcon } from "@solar-icons/react/linear/user-circle";

import LogoBlueIcon from "@assets/logo-blue.svg";
import LogoWhiteIcon from "@assets/logo-white.svg";
import { useUiStore, useUserStore } from "@hooks/stores";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { cx } from "@/cva.config";
import { Button } from "@components/Button";
import Container from "@components/Container";
import { Menu } from "@components/Menu";
import { CLOUD_API, DEVICE_API } from "@/ui.config";
import api from "@/api";
import { isOnDevice } from "@/main";
import { m } from "@localizations/messages.js";

interface UserProps {
  isLoggedIn: boolean;
  userEmail?: string;
  picture?: string;
  links?: { title: string; to: string }[];
}

export function NavbarBrand() {
  const isPhone = usePhoneLayout();
  return (
    <div className={cx("shrink-0 select-none", isPhone && "w-6 overflow-hidden")}>
      <img src={LogoBlueIcon} alt="JetKVM" className="h-6 max-w-none dark:hidden" />
      <img src={LogoWhiteIcon} alt="JetKVM" className="hidden h-6 max-w-none dark:block" />
    </div>
  );
}

export function NavbarUser({ isLoggedIn, userEmail, picture, links = [] }: UserProps) {
  const setUser = useUserStore(state => state.setUser);
  const setDisableVideoFocusTrap = useUiStore(state => state.setDisableVideoFocusTrap);
  const navigate = useNavigate();

  if (!isLoggedIn) return null;

  const logOut = async () => {
    const logoutUrl = isOnDevice ? `${DEVICE_API}/auth/logout` : `${CLOUD_API}/logout`;
    const res = await api.POST(logoutUrl);
    if (!res.ok) return;

    setUser(null);
    navigate("/");
  };

  return (
    <div className="inline-flex shrink-0 items-center rounded-lg bg-surface p-0.5 [&_svg]:size-[18px]">
      <Menu
        label={m.navbar_account()}
        align="end"
        onOpenChange={setDisableVideoFocusTrap}
        items={[
          ...links.map(({ title, to }) => ({
            id: to,
            label: title,
            section: userEmail,
            icon: DevicesIcon,
            onSelect: () => void navigate(to),
          })),
          {
            id: "log-out",
            label: m.log_out(),
            section: userEmail,
            icon: Logout2Icon,
            onSelect: () => void logOut(),
          },
        ]}
        trigger={props => (
          <Button
            {...props}
            size="XS"
            theme="blank"
            aria-label={m.navbar_account()}
            LeadingIcon={
              picture
                ? () => <img src={picture} alt="" className="size-[18px] rounded-full" />
                : UserCircleIcon
            }
          />
        )}
      />
    </div>
  );
}

export default function DashboardNavbar(user: UserProps) {
  return (
    <div className="w-full border-b border-line bg-column">
      <Container>
        <div className="flex h-14 items-center justify-between">
          <NavbarBrand />
          <NavbarUser {...user} />
        </div>
      </Container>
    </div>
  );
}
