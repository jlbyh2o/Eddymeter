import { fireEvent, screen } from "@testing-library/react";

/** Opens the select labeled name and picks the option labeled option. */
export async function pickOption(name: string, option: string) {
  fireEvent.click(screen.getByRole("combobox", { name }));
  const item = await screen.findByRole("option", { name: option });
  // The select picks an option on pointer release, as a real click does.
  fireEvent.pointerDown(item);
  fireEvent.mouseDown(item);
  fireEvent.pointerUp(item);
  fireEvent.mouseUp(item);
  fireEvent.click(item);
}
