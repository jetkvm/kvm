import { useLocation, useSearchParams } from "react-router";

import { Button, LinkButton } from "@components/Button";
import { GoogleIcon } from "@components/Icons";
import { FlowPage } from "@components/FlowPage";
import { CLOUD_API } from "@/ui.config";

interface AuthLayoutProps {
  title: string;
  description: string;
  action: string;
  cta: string;
  ctaHref: string;
}

export default function AuthLayout({ title, description, action, cta, ctaHref }: AuthLayoutProps) {
  const [sq] = useSearchParams();
  const location = useLocation();

  const returnTo = sq.get("returnTo") || location.state?.returnTo;
  const deviceId = sq.get("deviceId") || location.state?.deviceId;

  return (
    <FlowPage
      title={title}
      description={description}
      step={deviceId ? { current: 0, total: 2 } : undefined}
      action={<LinkButton to={ctaHref} text={cta} theme="blank" size="SM" />}
    >
      <form action={`${CLOUD_API}/oidc/google`} method="POST">
        {deviceId ? <input type="hidden" name="deviceId" value={deviceId} /> : null}
        {returnTo ? <input type="hidden" name="returnTo" value={returnTo} /> : null}
        <Button
          size="LG"
          theme="light"
          fullWidth
          textAlign="center"
          text={action}
          LeadingIcon={GoogleIcon}
          type="submit"
        />
      </form>
    </FlowPage>
  );
}
