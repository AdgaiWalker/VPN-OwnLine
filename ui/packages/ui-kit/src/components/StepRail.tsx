import React from "react";

export interface StepItem {
  id: string;
  label: string;
  state: "done" | "active" | "pending";
}

export function StepRail({ steps }: { steps: StepItem[] }) {
  return (
    <ol className="ownline-step-rail" aria-label="安装步骤">
      {steps.map((step, idx) => (
        <li key={step.id} data-state={step.state} aria-current={step.state === "active" ? "step" : undefined}>
          <span>{idx + 1}. {step.label}</span>
        </li>
      ))}
    </ol>
  );
}
