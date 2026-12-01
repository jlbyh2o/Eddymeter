import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { type DeviceGuide, deviceGuides, groupedGuides } from "@/lib/device-guides/registry";

/**
 * A select of device types from the guide registry, grouped by kind:
 * routers and firewalls, switches, and generic guides.
 */
export function DeviceTypePicker({
  id,
  value,
  onChange,
  guides = deviceGuides,
  placeholder = "Choose your device…",
  extraItems = [],
  label = "Device type",
  disabled = false,
}: {
  id: string;
  /** The picked guide's ID, or null. */
  value: string | null;
  onChange: (id: string) => void;
  /** The guides to offer; all of them by default. */
  guides?: DeviceGuide[];
  placeholder?: string;
  /** Items listed after the guides, such as "Not set". */
  extraItems?: { value: string; label: string }[];
  label?: string;
  disabled?: boolean;
}) {
  const items = [...guides.map((g) => ({ value: g.id, label: g.label })), ...extraItems];
  return (
    <div className="grid gap-2">
      <Label htmlFor={id}>{label}</Label>
      <Select<string | null>
        items={items}
        value={value}
        disabled={disabled}
        onValueChange={(v) => v && onChange(v)}
      >
        <SelectTrigger id={id} className="w-full sm:w-80">
          <SelectValue placeholder={placeholder} />
        </SelectTrigger>
        <SelectContent>
          {groupedGuides(guides).map((group) => (
            <SelectGroup key={group.value}>
              <SelectLabel>{group.label}</SelectLabel>
              {group.guides.map((g) => (
                <SelectItem key={g.id} value={g.id}>
                  {g.label}
                </SelectItem>
              ))}
            </SelectGroup>
          ))}
          {extraItems.length > 0 && (
            <SelectGroup>
              {extraItems.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectGroup>
          )}
        </SelectContent>
      </Select>
    </div>
  );
}
