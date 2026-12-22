import { LinkButton } from "@components/Button";
import { FlowPage } from "@components/FlowPage";
import { m } from "@localizations/messages.js";

export default function DevicesAlreadyAdopted() {
  return (
    <FlowPage title={m.already_adopted_title()} description={m.already_adopted_new_owner()}>
      <LinkButton
        to="/devices"
        size="LG"
        theme="light"
        fullWidth
        textAlign="center"
        text={m.back_to_devices()}
      />
    </FlowPage>
  );
}
