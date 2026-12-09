import React from "react";
import type { ResolvedError } from "@ownline/core-sdk";

export function ErrorCard({ resolved }: { resolved: ResolvedError }) {
  return (
    <section className="ownline-error-card" role="alert" aria-live="polite">
      <h3>{resolved.spec.title}</h3>
      <p>{resolved.spec.cause}</p>
      {resolved.spec.uncertain && (
        <p className="ownline-muted">提示：探测结果可能受本机网络或跨境线路影响，建议结合云控制台规则复核。</p>
      )}
      <ol>
        {resolved.spec.steps.map((step, i) => (
          <li key={i}>{step}</li>
        ))}
      </ol>
      <p className="ownline-cloud-hint">{resolved.cloudHint}</p>
    </section>
  );
}
