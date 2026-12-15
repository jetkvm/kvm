import { useEffect, useState } from "react";
import { useLocation, useSearchParams } from "react-router";

import { cloudLoginIsGoogle } from "@/cloudLogin";
import { CLOUD_API } from "@/ui.config";
import { Button, LinkButton } from "@components/Button";
import { FlowPage } from "@components/FlowPage";
import { GoogleIcon } from "@components/Icons";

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
  const [isGoogle, setIsGoogle] = useState(true);

  useEffect(() => {
    cloudLoginIsGoogle(CLOUD_API).then(setIsGoogle);
  }, []);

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
          LeadingIcon={isGoogle ? GoogleIcon : null}
          type="submit"
        />
      </form>
    </FlowPage>
  );
}
