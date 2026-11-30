import "@testing-library/jest-dom/vitest";
import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

// Vitest does not expose globals, so Testing Library cannot register its
// automatic cleanup; unmount rendered components after each test here.
afterEach(cleanup);
