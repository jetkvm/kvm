import { useState } from "react";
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

import { ConfirmDialog } from "@components/ConfirmDialog";
import InputField from "@components/InputField";
import type { CloudDevice } from "@routes/devices";
import { CLOUD_API } from "@/ui.config";
import api from "@/api";
import { m } from "@localizations/messages";

const action: ActionFunction = async ({ params, request }: ActionFunctionArgs) => {
  const { id } = params;
  const { name } = Object.fromEntries(await request.formData());

  if (!name || name === "") {
    return { message: m.rename_device_no_name() };
  }

  try {
    const res = await api.PUT(`${CLOUD_API}/devices/${id}`, {
      name,
    });
    if (!res.ok) {
      return { message: m.rename_device_error({ error: res.statusText }) };
    }
  } catch (e) {
    console.error(e);
    return { message: m.rename_device_error({ error: String(e) }) };
  }

  return redirect("/devices");
};

export default function DeviceIdRename() {
  const { id } = useParams();
  const device = useOutletContext<CloudDevice[]>().find(candidate => candidate.id === id);
  const error = useActionData() as { message: string } | undefined;
  const navigation = useNavigation();
  const navigate = useNavigate();
  const submit = useSubmit();
  const [name, setName] = useState(device?.name ?? "");

  if (!device) return <Navigate to="/devices" replace />;

  return (
    <ConfirmDialog
      open
      onClose={() => navigate("/devices")}
      title={m.rename_device_headline({ name: device.name || device.id })}
      confirmText={m.rename_device()}
      isConfirming={navigation.state !== "idle"}
      onConfirm={() => submit({ name }, { method: "POST" })}
    >
      <InputField
        aria-label={m.rename_device_new_name_label()}
        type="text"
        size="SM"
        autoFocus
        data-1p-ignore
        value={name}
        onChange={event => setName(event.target.value)}
        onFocus={event => event.target.select()}
        error={error?.message}
      />
    </ConfirmDialog>
  );
}

DeviceIdRename.action = action;
