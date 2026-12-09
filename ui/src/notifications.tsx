import React, { useEffect } from "react";
import toast, { Toast, Toaster, useToasterStore } from "react-hot-toast";
import { CheckCircleIcon } from "@phosphor-icons/react/CheckCircle";
import { XCircleIcon } from "@phosphor-icons/react/XCircle";

import { Panel } from "@components/Card";
import usePhoneLayout from "@hooks/usePhoneLayout";

interface NotificationOptions {
  duration?: number;
  // Add other options as needed
}

const ToastContent = ({
  icon,
  message,
  t,
}: {
  icon: React.ReactNode;
  message: string;
  t: Toast;
}) => (
  <Panel
    className={`${
      t.visible ? "animate-enter" : "animate-leave"
    } pointer-events-auto z-30 w-full max-w-sm rounded-lg`}
  >
    <div className="flex items-center gap-x-2 py-2.5 pr-3.5 pl-2.5">
      {icon}
      <p className="text-[13px] leading-5 font-medium text-ink">{message}</p>
    </div>
  </Panel>
);

const notifications = {
  success: (message: string, options?: NotificationOptions) => {
    return toast.custom(
      (t: Toast) => (
        <ToastContent
          icon={<CheckCircleIcon weight="fill" className="size-5 shrink-0 text-green-600" />}
          message={message}
          t={t}
        />
      ),
      { duration: 2000, ...options },
    );
  },

  error: (message: string, options?: NotificationOptions) => {
    return toast.custom(
      (t: Toast) => (
        <ToastContent
          icon={<XCircleIcon weight="fill" className="size-5 shrink-0 text-red-500" />}
          message={message}
          t={t}
        />
      ),
      { duration: 2000, ...options },
    );
  },
};

function useMaxToasts(max: number) {
  const { toasts } = useToasterStore();

  useEffect(() => {
    toasts
      .filter((t: Toast) => t.visible) // Only consider visible toasts
      .filter((_: Toast, i: number) => i >= max) // Is toast index over limit?
      .forEach((t: Toast) => toast.dismiss(t.id)); // Dismiss – Use toast.remove(t.id) for no exit animation
  }, [toasts, max]);
}

export function Notifications({
  max = 10,
  ...props
}: React.ComponentProps<typeof Toaster> & {
  max?: number;
}) {
  useMaxToasts(max);
  const isPhone = usePhoneLayout();

  return <Toaster containerStyle={isPhone ? { top: 62 } : undefined} {...props} />;
}

// eslint-disable-next-line react-refresh/only-export-components
export default Object.assign(Notifications, {
  success: notifications.success,
  error: notifications.error,
});
