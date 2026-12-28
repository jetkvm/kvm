import React from "react";
import { useNavigation } from "react-router";

export default function Fieldset({
  children,
  disabled,
}: {
  children: React.ReactNode;
  disabled?: boolean;
}) {
  const navigation = useNavigation();
  return (
    <fieldset
      disabled={
        disabled ??
        ((navigation.state === "submitting" || navigation.state === "loading") &&
          navigation.formMethod?.toLowerCase() === "post")
      }
    >
      {children}
    </fieldset>
  );
}
