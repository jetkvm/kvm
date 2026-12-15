import { useState, useEffect } from "react";
import { useLocation, useRevalidator } from "react-router";

import { useLocalAuthModalStore } from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { Button } from "@components/Button";
import { InputFieldWithLabel } from "@/components/InputField";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import api from "@/api";
import { m } from "@localizations/messages.js";

export const MIN_PASSWORD_LENGTH = 8;
export const MAX_PASSWORD_LENGTH = 72;

export default function SettingsAccessLocalAuthRoute() {
  const { setModalView } = useLocalAuthModalStore();
  const { navigateTo } = useDeviceUiNavigation();
  const location = useLocation();
  const init = location.state?.init;

  useEffect(() => {
    if (!init) {
      navigateTo("..");
    } else {
      setModalView(init);
    }
  }, [init, navigateTo, setModalView]);

  return <LocalAuthFlow onClose={() => navigateTo("..")} />;
}

function LocalAuthFlow({ onClose }: Readonly<{ onClose: () => void }>) {
  const { modalView, setModalView } = useLocalAuthModalStore();
  const [error, setError] = useState<string | null>(null);
  const [isSubmitting, setIsSubmitting] = useState(false);
  const revalidator = useRevalidator();

  const handleCreatePassword = async (password: string, confirmPassword: string) => {
    if (isSubmitting) return;

    if (password === "") {
      setError(m.local_auth_error_enter_password());
      return;
    }

    if (password.length < MIN_PASSWORD_LENGTH) {
      setError(m.local_auth_error_password_too_short());
      return;
    }

    if (password.length > MAX_PASSWORD_LENGTH) {
      setError(m.local_auth_error_password_too_long());
      return;
    }

    if (password !== confirmPassword) {
      setError(m.local_auth_error_passwords_not_match());
      return;
    }

    setError(null);
    setIsSubmitting(true);
    try {
      const res = await api.POST("/auth/password-local", { password });
      if (res.ok) {
        setModalView("creationSuccess");
        // The rest of the app needs to revalidate the device authMode
        revalidator.revalidate();
      } else {
        const data = await res.json();
        setError(data.error || m.local_auth_error_setting_password());
      }
    } catch (error) {
      console.error(error);
      setError(m.local_auth_error_setting_password());
    } finally {
      setIsSubmitting(false);
    }
  };

  const handleUpdatePassword = async (
    oldPassword: string,
    newPassword: string,
    confirmNewPassword: string,
  ) => {
    if (isSubmitting) return;

    if (oldPassword === "") {
      setError(m.local_auth_error_enter_old_password());
      return;
    }

    if (newPassword === "") {
      setError(m.local_auth_error_enter_new_password());
      return;
    }

    // Only validate length for new password, not old password (may be shorter from before this requirement)
    if (newPassword.length < MIN_PASSWORD_LENGTH) {
      setError(m.local_auth_error_password_too_short());
      return;
    }

    if (newPassword.length > MAX_PASSWORD_LENGTH) {
      setError(m.local_auth_error_password_too_long());
      return;
    }

    if (newPassword !== confirmNewPassword) {
      setError(m.local_auth_error_passwords_not_match());
      return;
    }

    setError(null);
    setIsSubmitting(true);
    try {
      const res = await api.PUT("/auth/password-local", {
        oldPassword,
        newPassword,
      });

      if (res.ok) {
        setModalView("updateSuccess");
        // The rest of the app needs to revalidate the device authMode
        revalidator.revalidate();
      } else {
        const data = await res.json();
        setError(data.error || m.local_auth_error_changing_password());
      }
    } catch (error) {
      console.error(error);
      setError(m.local_auth_error_changing_password());
    } finally {
      setIsSubmitting(false);
    }
  };

  const handleDeletePassword = async (password: string) => {
    if (isSubmitting) return;

    if (password === "") {
      setError(m.local_auth_error_enter_current_password());
      return;
    }

    setError(null);
    setIsSubmitting(true);
    try {
      const res = await api.DELETE("/auth/local-password", { password });
      if (res.ok) {
        setModalView("deleteSuccess");
        // The rest of the app needs to revalidate the device authMode
        revalidator.revalidate();
      } else {
        const data = await res.json();
        setError(data.error || m.local_auth_error_disabling_password());
      }
    } catch (error) {
      console.error(error);
      setError(m.local_auth_error_disabling_password());
    } finally {
      setIsSubmitting(false);
    }
  };

  return (
    <>
      {modalView === "createPassword" && (
        <CreatePasswordForm
          onSetPassword={handleCreatePassword}
          onCancel={onClose}
          error={error}
          isSubmitting={isSubmitting}
        />
      )}

      {modalView === "deletePassword" && (
        <DeletePasswordForm
          onDeletePassword={handleDeletePassword}
          onCancel={onClose}
          error={error}
          isSubmitting={isSubmitting}
        />
      )}

      {modalView === "updatePassword" && (
        <UpdatePasswordForm
          onUpdatePassword={handleUpdatePassword}
          onCancel={onClose}
          error={error}
          isSubmitting={isSubmitting}
        />
      )}

      {modalView === "creationSuccess" && (
        <PasswordResult
          headline={m.local_auth_success_password_set_title()}
          description={m.local_auth_success_password_set_description()}
          onClose={onClose}
        />
      )}

      {modalView === "deleteSuccess" && (
        <PasswordResult
          headline={m.local_auth_success_password_disabled_title()}
          description={m.local_auth_success_password_disabled_description()}
          onClose={onClose}
        />
      )}

      {modalView === "updateSuccess" && (
        <PasswordResult
          headline={m.local_auth_success_password_updated_title()}
          description={m.local_auth_success_password_updated_description()}
          onClose={onClose}
        />
      )}
    </>
  );
}

function CreatePasswordForm({
  onSetPassword,
  onCancel,
  error,
  isSubmitting,
}: {
  onSetPassword: (password: string, confirmPassword: string) => void;
  onCancel: () => void;
  error: string | null;
  isSubmitting: boolean;
}) {
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");

  return (
    <form
      className="space-y-6"
      aria-busy={isSubmitting}
      onSubmit={e => {
        e.preventDefault();
        onSetPassword(password, confirmPassword);
      }}
    >
      <SettingsPageHeader
        title={m.local_auth_create_title()}
        description={m.local_auth_create_description()}
      />
      <SettingsSection>
        <InputFieldWithLabel
          label={m.local_auth_create_new_password_label()}
          type="password"
          disabled={isSubmitting}
          placeholder={m.local_auth_create_new_password_placeholder()}
          value={password}
          autoFocus
          onChange={e => setPassword(e.target.value)}
        />
        <InputFieldWithLabel
          label={m.local_auth_confirm_new_password_label()}
          type="password"
          disabled={isSubmitting}
          placeholder={m.local_auth_create_confirm_password_placeholder()}
          value={confirmPassword}
          onChange={e => setConfirmPassword(e.target.value)}
        />

        <div className="flex gap-x-2">
          <Button
            size="SM"
            theme="primary"
            text={m.local_auth_create_secure_button()}
            type="submit"
            loading={isSubmitting}
            disabled={isSubmitting}
          />
          <Button
            size="SM"
            theme="light"
            text={m.local_auth_create_not_now_button()}
            type="button"
            disabled={isSubmitting}
            onClick={onCancel}
          />
        </div>
        {error && (
          <p role="alert" className="text-[13px] text-danger-ink">
            {error}
          </p>
        )}
      </SettingsSection>
    </form>
  );
}

function DeletePasswordForm({
  onDeletePassword,
  onCancel,
  error,
  isSubmitting,
}: {
  onDeletePassword: (password: string) => void;
  onCancel: () => void;
  error: string | null;
  isSubmitting: boolean;
}) {
  const [password, setPassword] = useState("");

  return (
    <form
      className="space-y-6"
      aria-busy={isSubmitting}
      onSubmit={e => {
        e.preventDefault();
        onDeletePassword(password);
      }}
    >
      <SettingsPageHeader
        title={m.local_auth_disable_local_device_protection_title()}
        description={m.local_auth_disable_local_device_protection_description()}
      />
      <SettingsSection>
        <InputFieldWithLabel
          label={m.local_auth_current_password_label()}
          type="password"
          disabled={isSubmitting}
          placeholder={m.local_auth_enter_current_password_placeholder()}
          value={password}
          onChange={e => setPassword(e.target.value)}
        />
        <div className="flex gap-x-2">
          <Button
            size="SM"
            theme="danger"
            text={m.local_auth_disable_protection_button()}
            type="submit"
            loading={isSubmitting}
            disabled={isSubmitting}
          />
          <Button
            size="SM"
            theme="light"
            text={m.cancel()}
            type="button"
            disabled={isSubmitting}
            onClick={onCancel}
          />
        </div>
        {error && (
          <p role="alert" className="text-[13px] text-danger-ink">
            {error}
          </p>
        )}
      </SettingsSection>
    </form>
  );
}

function UpdatePasswordForm({
  onUpdatePassword,
  onCancel,
  error,
  isSubmitting,
}: {
  onUpdatePassword: (oldPassword: string, newPassword: string, confirmNewPassword: string) => void;
  onCancel: () => void;
  error: string | null;
  isSubmitting: boolean;
}) {
  const [oldPassword, setOldPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmNewPassword, setConfirmNewPassword] = useState("");

  return (
    <form
      className="space-y-6"
      aria-busy={isSubmitting}
      onSubmit={e => {
        e.preventDefault();
        onUpdatePassword(oldPassword, newPassword, confirmNewPassword);
      }}
    >
      <SettingsPageHeader
        title={m.local_auth_change_local_device_password_title()}
        description={m.local_auth_change_local_device_password_description()}
      />
      <SettingsSection>
        <InputFieldWithLabel
          label={m.local_auth_current_password_label()}
          type="password"
          disabled={isSubmitting}
          placeholder={m.local_auth_enter_current_password_placeholder()}
          value={oldPassword}
          onChange={e => setOldPassword(e.target.value)}
        />
        <InputFieldWithLabel
          label={m.local_auth_new_password_label()}
          type="password"
          disabled={isSubmitting}
          placeholder={m.local_auth_enter_new_password_placeholder()}
          value={newPassword}
          onChange={e => setNewPassword(e.target.value)}
        />
        <InputFieldWithLabel
          label={m.local_auth_confirm_new_password_label()}
          type="password"
          disabled={isSubmitting}
          placeholder={m.local_auth_reenter_new_password_placeholder()}
          value={confirmNewPassword}
          onChange={e => setConfirmNewPassword(e.target.value)}
        />
        <div className="flex gap-x-2">
          <Button
            size="SM"
            theme="primary"
            text={m.local_auth_update_password_button()}
            type="submit"
            loading={isSubmitting}
            disabled={isSubmitting}
          />
          <Button
            size="SM"
            theme="light"
            text={m.cancel()}
            type="button"
            disabled={isSubmitting}
            onClick={onCancel}
          />
        </div>
        {error && (
          <p role="alert" className="text-[13px] text-danger-ink">
            {error}
          </p>
        )}
      </SettingsSection>
    </form>
  );
}

function PasswordResult({
  headline,
  description,
  onClose,
}: {
  headline: string;
  description: string;
  onClose: () => void;
}) {
  return (
    <>
      <SettingsPageHeader title={headline} description={description} />
      <div>
        <Button size="SM" theme="primary" text={m.close()} onClick={onClose} />
      </div>
    </>
  );
}
