import { useMutation, useQueryClient } from "@tanstack/react-query";
import type * as React from "react";
import { useCallback, useEffect, useRef, useState } from "react";
import { BrandMark } from "@/components/brand-mark";
import { errorText, FormError } from "@/components/form-error";
import { UnsavedChangesContext } from "@/components/settings/settings-section";
import { meQueryKey, setupStatusQueryOptions, type User } from "@/lib/auth";
import {
  completeSetup,
  FIRST_SIGNED_IN_STEP,
  isSkippable,
  nextStep,
  previousStep,
  type SetupProgress,
  type StepId,
  saveSetupProgress,
  setupProgressQueryKey,
  updateSkipped,
} from "@/lib/setup-wizard";
import {
  AdminStep,
  CollectionStep,
  DeviceStep,
  DoneStep,
  InterfacesStep,
  OrganizationStep,
  ReferenceDataStep,
  type StepProps,
  WelcomeStep,
} from "./steps";
import { WizardProgress } from "./wizard-layout";

interface SetupWizardProps {
  /** The step to show. */
  step: StepId;
  /** The signed-in admin, or null before the first admin exists. */
  user: User | null;
  /** The saved wizard state; null before anyone can sign in. */
  progress: SetupProgress | null;
  /** Shows another step, for example by changing the address. */
  onStepChange: (step: StepId) => void;
  /** Called once setup is marked complete. */
  onFinished: () => void;
  /** Called once a configuration backup is restored instead. */
  onRestored: () => void;
}

/**
 * The first-run setup wizard. Before the first admin exists it shows the
 * welcome and account steps; creating the account signs the admin in, and
 * the remaining steps save their progress on the server so a reload
 * resumes where the admin left off.
 */
export function SetupWizard({
  step,
  user,
  progress,
  onStepChange,
  onFinished,
  onRestored,
}: SetupWizardProps) {
  const queryClient = useQueryClient();
  const [skipped, setSkipped] = useState<StepId[]>(progress?.skipped ?? []);
  const [unsavedForms, setUnsavedForms] = useState<Record<string, boolean>>({});
  const unsaved = Object.values(unsavedForms).some(Boolean);
  const reportUnsaved = useCallback((form: string, value: boolean) => {
    setUnsavedForms((prev) => (prev[form] === value ? prev : { ...prev, [form]: value }));
  }, []);

  const save = useMutation({
    mutationFn: ({ to, skipped }: { to: StepId; skipped: StepId[] }) =>
      saveSetupProgress(to, skipped),
    // A save that was still in flight when setup was finished must not
    // overwrite the completed state; the server never un-completes it.
    onSuccess: (next) =>
      queryClient.setQueryData<SetupProgress>(setupProgressQueryKey, (old) =>
        old?.completed && !next.completed ? old : next,
      ),
  });
  const finish = useMutation({
    mutationFn: completeSetup,
    onSuccess: (next) => {
      queryClient.setQueryData(setupProgressQueryKey, next);
      onFinished();
    },
  });

  const goTo = (to: StepId, nextSkipped: StepId[] = skipped, signedIn = user !== null) => {
    setSkipped(nextSkipped);
    if (signedIn) {
      save.mutate({ to, skipped: nextSkipped });
    }
    onStepChange(to);
  };

  const back = previousStep(step);
  const stepProps: StepProps = {
    unsaved,
    onBack: back ? () => goTo(back) : undefined,
    onNext: (options) => {
      const to = nextStep(step);
      if (!to) {
        return;
      }
      const nextSkipped = isSkippable(step)
        ? updateSkipped(skipped, step, options?.skipped === true)
        : skipped;
      goTo(to, nextSkipped);
    },
  };

  // Move focus to the new step's heading, so keyboard and screen reader
  // users start at the top of it.
  const heading = useRef<HTMLHeadingElement>(null);
  const firstRender = useRef(true);
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs when the step changes.
  useEffect(() => {
    if (firstRender.current) {
      firstRender.current = false;
      return;
    }
    heading.current?.focus();
  }, [step]);

  let content: React.ReactNode;
  switch (step) {
    case "welcome":
      content = (
        <WelcomeStep
          {...stepProps}
          // Only a fresh install can restore a backup.
          onRestored={
            user === null
              ? () => {
                  queryClient.setQueryData(setupStatusQueryOptions.queryKey, {
                    needs_setup: false,
                  });
                  onRestored();
                }
              : undefined
          }
        />
      );
      break;
    case "admin":
      content = (
        <AdminStep
          {...stepProps}
          user={user}
          onCreated={(created) => {
            queryClient.setQueryData(meQueryKey, created);
            queryClient.setQueryData(setupStatusQueryOptions.queryKey, { needs_setup: false });
            // The new admin is signed in now, so progress can be saved.
            goTo(FIRST_SIGNED_IN_STEP, skipped, true);
          }}
        />
      );
      break;
    case "organization":
      content = <OrganizationStep {...stepProps} />;
      break;
    case "collection":
      content = <CollectionStep {...stepProps} />;
      break;
    case "reference-data":
      content = <ReferenceDataStep {...stepProps} />;
      break;
    case "device":
      content = <DeviceStep {...stepProps} />;
      break;
    case "interfaces":
      content = <InterfacesStep {...stepProps} />;
      break;
    case "done":
      content = (
        <DoneStep
          {...stepProps}
          skipped={skipped}
          finishing={finish.isPending}
          error={finish.error}
          onFinish={() => finish.mutate()}
        />
      );
      break;
  }

  return (
    <div className="min-h-screen bg-background">
      <header className="sticky top-0 z-20 border-b bg-card/90 backdrop-blur-sm">
        <div className="mx-auto flex h-14 max-w-6xl items-center gap-2.5 px-4">
          <BrandMark />
          <span className="font-semibold tracking-tight">Eddymeter</span>
          <span className="text-muted-foreground">/</span>
          <span className="text-sm text-muted-foreground">Setup</span>
        </div>
      </header>
      <div className="mx-auto grid max-w-6xl gap-6 px-4 py-6 md:grid-cols-[13rem_1fr] md:py-10">
        <aside>
          <WizardProgress current={step} skipped={skipped} />
        </aside>
        <main className="min-w-0 max-w-3xl space-y-6">
          <h1
            ref={heading}
            tabIndex={-1}
            className="text-2xl font-semibold tracking-tight outline-none"
          >
            {stepHeadings[step]}
          </h1>
          {/* Saving progress failing doesn't stop the wizard; it only
              means a reload starts at an earlier step. */}
          <FormError
            message={save.error ? `Your progress wasn't saved: ${errorText(save.error)}` : null}
          />
          <UnsavedChangesContext.Provider value={reportUnsaved}>
            {/* A key per step resets the forms' state between steps. */}
            <div key={step}>{content}</div>
          </UnsavedChangesContext.Provider>
        </main>
      </div>
    </div>
  );
}

const stepHeadings: Record<StepId, string> = {
  welcome: "Welcome to Eddymeter",
  admin: "Create the admin account",
  organization: "Your organization",
  collection: "Flow collection",
  "reference-data": "Reference data",
  device: "Add your first device",
  interfaces: "Confirm interface roles",
  done: "You're all set",
};
