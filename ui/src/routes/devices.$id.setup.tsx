import { Form, redirect, useActionData, useParams, useSearchParams } from "react-router";
import type {
  ActionFunction,
  ActionFunctionArgs,
  LoaderFunction,
  LoaderFunctionArgs,
} from "react-router";

import api from "@/api";
import { checkAuth } from "@/main";
import { CLOUD_API } from "@/ui.config";
import { Button } from "@components/Button";
import Fieldset from "@components/Fieldset";
import { FlowPage } from "@components/FlowPage";
import { InputFieldWithLabel } from "@components/InputField";
import { m } from "@localizations/messages.js";

const loader: LoaderFunction = async ({ params }: LoaderFunctionArgs) => {
  await checkAuth();
  const res = await fetch(`${CLOUD_API}/devices/${params.id}`, {
    method: "GET",
    mode: "cors",
    credentials: "include",
  });

  if (res.ok) {
    return res.json();
  } else {
    return redirect("/devices");
  }
};

const action: ActionFunction = async ({ request }: ActionFunctionArgs) => {
  const form = await request.formData();
  const name = form.get("name");
  const id = form.get("id") as string;
  const returnTo = form.get("returnTo") as string | null;

  if (!name || name === "") {
    return { error: m.register_device_no_name() };
  }

  try {
    const res = await api.PUT(`${CLOUD_API}/devices/${id}`, { name });

    if (res.ok) {
      return redirect(returnTo ?? `/devices/${id}`);
    } else {
      return { error: m.register_device_error({ error: res.statusText }) };
    }
  } catch (e) {
    console.error(e);
    return { error: m.register_device_error({ error: String(e) }) };
  }
};

export default function SetupRoute() {
  const action = useActionData() as { error?: string };
  const { id } = useParams() as { id: string };
  const [sp] = useSearchParams();
  const returnTo = sp.get("returnTo");

  return (
    <FlowPage
      step={{ current: 1, total: 2 }}
      title="Let's name your device"
      description={m.register_device_name_description()}
    >
      <Fieldset>
        <Form method="POST" className="space-y-4">
          <InputFieldWithLabel
            size="LG"
            label={m.register_device_name_label()}
            type="text"
            name="name"
            placeholder={m.register_device_name_placeholder()}
            autoFocus
            data-1p-ignore
            error={action?.error?.toString()}
          />

          <input type="hidden" name="id" value={id} />
          {returnTo && <input type="hidden" name="redirect" value={returnTo} />}
          <Button
            size="LG"
            theme="primary"
            fullWidth
            textAlign="center"
            type="submit"
            text={m.register_device_finish_button()}
          />
        </Form>
      </Fieldset>
    </FlowPage>
  );
}

SetupRoute.loader = loader;
SetupRoute.action = action;
