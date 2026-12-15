import { MacroForm } from "@components/MacroForm";

import { Case } from "../../Case";

const lockScreen = () => ({
  name: "Lock screen",
  steps: [
    { keys: ["KeyL"], modifiers: ["MetaLeft"], delay: 200 },
    { keys: ["Enter"], modifiers: [], delay: 500 },
  ],
});

export default function MacroFormLab() {
  return (
    <>
      <Case title="New macro" className="max-w-2xl">
        <MacroForm
          initialData={{ name: "", steps: [{ keys: [], modifiers: [], delay: 200 }] }}
          onSubmit={async () => undefined}
          onCancel={() => undefined}
        />
      </Case>

      <Case title="Existing macro" className="max-w-2xl">
        <MacroForm
          initialData={lockScreen()}
          onSubmit={async () => undefined}
          onCancel={() => undefined}
        />
      </Case>

      <Case title="Submitting" className="max-w-2xl">
        <MacroForm
          initialData={lockScreen()}
          onSubmit={async () => undefined}
          onCancel={() => undefined}
          isSubmitting
        />
      </Case>
    </>
  );
}
