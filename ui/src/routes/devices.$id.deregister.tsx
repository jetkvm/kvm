import {
  Navigate,
  redirect,
  useActionData,
  useNavigate,
  useNavigation,
  useOutletContext,
  useParams,
  useSubmit,
} from "react-router";
import type { ActionFunction, ActionFunctionArgs } from "react-router";

import { CLOUD_API } from "@/ui.config";
import { ConfirmDialog } from "@components/ConfirmDialog";
import { m } from "@localizations/messages.js";
import type { CloudDevice } from "@routes/devices";

const action: ActionFunction = async ({ request }: ActionFunctionArgs) => {
  const deviceId = (await request.formData()).get("deviceId") as string;

  try {
    const res = await fetch(`${CLOUD_API}/devices/${deviceId}`, {
      method: "DELETE",
      credentials: "include",
      headers: { "Content-Type": "application/json" },
      mode: "cors",
    });

    if (!res.ok) {
      return { message: m.deregister_error({ status: res.statusText }) };
    }
  } catch (e) {
    console.error(e);
    const message = e instanceof Error ? e.message : String(e);
    return { message: m.deregister_error({ status: message }) };
  }

  return redirect("/devices");
};

export default function DevicesIdDeregister() {
  const { id } = useParams();
  const device = useOutletContext<CloudDevice[]>().find(candidate => candidate.id === id);
  const error = useActionData() as { message: string } | undefined;
  const navigation = useNavigation();
  const navigate = useNavigate();
  const submit = useSubmit();

  if (!device) return <Navigate to="/devices" replace />;

  return (
    <ConfirmDialog
      open
      variant="danger"
      onClose={() => navigate("/devices")}
      title={m.deregister_headline({ device: device.name || device.id })}
      description={m.deregister_description()}
      confirmText={m.deregister_from_cloud()}
      isConfirming={navigation.state !== "idle"}
      onConfirm={() => submit({ deviceId: device.id }, { method: "POST" })}
    >
      {error?.message && (
        <p role="alert" className="text-danger-ink">
          {error.message}
        </p>
      )}
    </ConfirmDialog>
  );
}

DevicesIdDeregister.action = action;
