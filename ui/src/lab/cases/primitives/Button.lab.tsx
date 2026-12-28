import { ArrowRightIcon } from "@phosphor-icons/react/ArrowRight";
import { DownloadSimpleIcon } from "@phosphor-icons/react/DownloadSimple";
import { PlusIcon } from "@phosphor-icons/react/Plus";
import { TrashIcon } from "@phosphor-icons/react/Trash";

import { Button, LinkButton } from "@components/Button";

import { Case } from "../../Case";

const themes = ["primary", "light", "blank", "subtle", "danger", "lightDanger"] as const;
const sizes = ["XS", "SM", "MD", "LG", "XL"] as const;

export default function ButtonLab() {
  return (
    <>
      <Case title="Themes">
        {themes.map(theme => (
          <Button key={theme} theme={theme} size="MD" text={theme} />
        ))}
      </Case>

      <Case title="Sizes">
        {sizes.map(size => (
          <Button key={size} theme="primary" size={size} text={`Size ${size}`} />
        ))}
        {sizes.map(size => (
          <Button key={size} theme="light" size={size} text={`Size ${size}`} />
        ))}
      </Case>

      <Case title="Icons">
        <Button theme="primary" size="MD" text="Add macro" LeadingIcon={PlusIcon} />
        <Button theme="light" size="MD" text="Download" LeadingIcon={DownloadSimpleIcon} />
        <Button theme="light" size="MD" text="Continue" TrailingIcon={ArrowRightIcon} />
        <Button theme="danger" size="MD" text="Delete" LeadingIcon={TrashIcon} />
        <Button theme="light" size="MD" LeadingIcon={PlusIcon} aria-label="Add" />
        <Button theme="blank" size="SM" LeadingIcon={TrashIcon} aria-label="Delete" />
      </Case>

      <Case title="Disabled">
        {themes.map(theme => (
          <Button key={theme} theme={theme} size="MD" text={theme} disabled />
        ))}
      </Case>

      <Case title="Loading">
        {themes.map(theme => (
          <Button key={theme} theme={theme} size="MD" text={theme} loading />
        ))}
        <Button theme="primary" size="SM" text="Saving" loading />
        <Button theme="light" size="XS" text="Saving" loading />
      </Case>

      <Case title="Full width" className="max-w-sm space-y-3">
        <Button theme="primary" size="LG" text="Log in" fullWidth />
        <Button theme="light" size="LG" text="Cancel" fullWidth />
        <Button theme="light" size="MD" text="Left aligned" textAlign="left" fullWidth />
      </Case>

      <Case title="Link button">
        <LinkButton to="#primitives/Button" theme="primary" size="MD" text="Primary link" />
        <LinkButton to="#primitives/Button" theme="light" size="MD" text="Light link" />
        <LinkButton
          to="#primitives/Button"
          theme="blank"
          size="SM"
          text="Blank link"
          TrailingIcon={ArrowRightIcon}
        />
      </Case>
    </>
  );
}
