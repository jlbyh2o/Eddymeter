import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import type { Role } from "@/lib/auth";

export const roleLabels: Record<Role, string> = {
  admin: "Admin",
  viewer: "Viewer",
};

const roleItems = (Object.keys(roleLabels) as Role[]).map((value) => ({
  value,
  label: roleLabels[value],
}));

/** A labeled role picker. */
export function RoleSelect({
  id,
  value,
  onChange,
}: {
  id: string;
  value: Role;
  onChange: (role: Role) => void;
}) {
  return (
    <div className="grid gap-2">
      <Label htmlFor={id}>Role</Label>
      <Select items={roleItems} value={value} onValueChange={(role) => role && onChange(role)}>
        <SelectTrigger id={id} className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {roleItems.map((item) => (
            <SelectItem key={item.value} value={item.value}>
              {item.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <p className="text-xs text-muted-foreground">
        {value === "admin"
          ? "Admins can change settings and manage users."
          : "Viewers can view, filter, and export data."}
      </p>
    </div>
  );
}
