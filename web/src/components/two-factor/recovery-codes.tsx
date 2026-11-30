import { CommandBlock } from "@/components/command-block";

/** Shows new recovery codes once, with instructions to save them. */
export function RecoveryCodes({ codes }: { codes: string[] }) {
  return (
    <div className="grid gap-3">
      <p className="text-sm">
        Save these recovery codes somewhere safe, such as a password manager. Each one signs you in
        once if you lose your phone. <strong>They won't be shown again.</strong>
      </p>
      <CommandBlock title="Recovery codes" code={codes.join("\n")} />
    </div>
  );
}
