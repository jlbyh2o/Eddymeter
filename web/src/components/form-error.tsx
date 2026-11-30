import { CircleAlertIcon } from "lucide-react";
import { Alert, AlertDescription } from "@/components/ui/alert";

/** Shows an error message above or inside a form, if there is one. */
export function FormError({ message }: { message: string | null | undefined }) {
  if (!message) {
    return null;
  }
  return (
    <Alert variant="destructive">
      <CircleAlertIcon />
      <AlertDescription>{message}</AlertDescription>
    </Alert>
  );
}

/** Returns a message to show for a failed request. */
export function errorText(error: unknown): string | null {
  if (!error) {
    return null;
  }
  return error instanceof Error ? error.message : "Something went wrong.";
}
