import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { Meter } from "./Meter";

describe("Meter", () => {
  it("renders an accessible meter coloured by threshold", () => {
    render(<Meter value={98} label="nas-01 memory" />);
    const m = screen.getByRole("meter", { name: "nas-01 memory" });
    expect(m).toHaveAttribute("aria-valuenow", "98");
    expect((m.firstChild as HTMLElement).style.background).toBe("rgb(248, 113, 113)");
    expect(screen.getByText("98%")).toBeInTheDocument();
  });
  it("shows a dash without data", () => {
    render(<Meter value={null} label="x" />);
    expect(screen.getByText("—")).toBeInTheDocument();
  });
});
