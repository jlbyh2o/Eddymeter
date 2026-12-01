import { useMutation, useQueryClient } from "@tanstack/react-query";
import type * as React from "react";
import { createContext, useContext, useEffect, useId } from "react";
import { errorText, FormError } from "@/components/form-error";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ApiError } from "@/lib/api";
import {
  type SettingsInput,
  type SettingsResponse,
  type SettingsSection,
  settingsQueryOptions,
  updateSettings,
} from "@/lib/settings";

/**
 * Props shared by the settings section forms. The Settings page and the
 * setup wizard both render them.
 */
export interface SectionFormProps {
  data: SettingsResponse;
  /** Whether the user may change settings; viewers see them read-only. */
  canEdit: boolean;
  /** Called after a successful save, for example to go to the next step. */
  onSaved?: (data: SettingsResponse) => void;
  /** The save button's label; "Save" by default. */
  submitLabel?: string;
}

/**
 * Saves one settings section and stores the server's response as the
 * current settings.
 */
export function useSaveSection<S extends SettingsSection>(
  section: S,
  onSaved?: (data: SettingsResponse) => void,
) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (value: SettingsInput[S]) => updateSettings(section, value),
    onSuccess: (data) => {
      queryClient.setQueryData(settingsQueryOptions.queryKey, data);
      onSaved?.(data);
    },
  });
}

/**
 * Receives each settings form's unsaved state, keyed by an ID unique to the
 * form.
 * The setup wizard provides it, so it can stop the admin from moving on
 * with unsaved changes; elsewhere it is not provided.
 */
export const UnsavedChangesContext = createContext<
  ((form: string, unsaved: boolean) => void) | null
>(null);

/** Returns the message to show above a form: errors not tied to a field. */
export function generalError(error: unknown): string | null {
  if (error instanceof ApiError && Object.keys(error.fields).length > 0) {
    return null;
  }
  return errorText(error);
}

interface SectionCardProps {
  title: string;
  description: React.ReactNode;
  canEdit: boolean;
  /** Whether the form differs from the saved settings. */
  dirty: boolean;
  pending: boolean;
  saved: boolean;
  /** A message for the whole form, such as a failed request. */
  error: string | null;
  submitLabel?: string;
  onSubmit: () => void;
  children: React.ReactNode;
}

/** A card holding one settings section's form, with its save button. */
export function SectionCard({
  title,
  description,
  canEdit,
  dirty,
  pending,
  saved,
  error,
  submitLabel = "Save",
  onSubmit,
  children,
}: SectionCardProps) {
  const formId = useId();
  const reportUnsaved = useContext(UnsavedChangesContext);
  const unsaved = canEdit && dirty;
  useEffect(() => {
    if (!reportUnsaved) {
      return;
    }
    reportUnsaved(formId, unsaved);
    return () => reportUnsaved(formId, false);
  }, [reportUnsaved, formId, unsaved]);

  return (
    <Card>
      <form
        className="flex flex-col gap-(--card-spacing)"
        aria-label={title}
        // The forms check input themselves, with messages that say what to
        // enter, instead of the browser's validation bubbles.
        noValidate
        onSubmit={(event) => {
          event.preventDefault();
          if (canEdit) {
            onSubmit();
          }
        }}
      >
        <CardHeader>
          <CardTitle>{title}</CardTitle>
          <CardDescription>{description}</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-4">
          <FormError message={error} />
          <fieldset disabled={!canEdit} className="grid min-w-0 gap-4">
            {children}
          </fieldset>
        </CardContent>
        {canEdit && (
          <CardFooter className="gap-3">
            <Button type="submit" disabled={pending || !dirty}>
              {submitLabel}
            </Button>
            {saved && !dirty && (
              <p role="status" className="text-sm text-muted-foreground">
                Saved.
              </p>
            )}
          </CardFooter>
        )}
      </form>
    </Card>
  );
}

interface SettingFieldProps extends React.ComponentProps<typeof Input> {
  id: string;
  label: string;
  hint?: React.ReactNode;
  error?: string;
}

/** A labeled input with a hint and the server's message for the field. */
export function SettingField({ id, label, hint, error, ...props }: SettingFieldProps) {
  return (
    <div className="grid gap-2">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        name={id}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? `${id}-error` : undefined}
        {...props}
      />
      <FieldMessages id={id} hint={hint} error={error} />
    </div>
  );
}

/** Shows a field's error, if any, and its hint. */
export function FieldMessages({
  id,
  hint,
  error,
}: {
  id: string;
  hint?: React.ReactNode;
  error?: string;
}) {
  return (
    <>
      {error && (
        <p id={`${id}-error`} className="text-xs text-destructive">
          {error}
        </p>
      )}
      {hint && <div className="text-xs text-muted-foreground">{hint}</div>}
    </>
  );
}
