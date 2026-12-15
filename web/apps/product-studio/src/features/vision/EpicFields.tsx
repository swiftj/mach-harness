import { Plus, X } from "lucide-react";
import { Button, Field, Input } from "@mach/ui";
import { DEMO_LABEL, FOR_LABEL, type ScopeValues } from "./scope";

/** An epic's acceptance criteria, one input each, as the epic form and the split write them. */
export function CriteriaList({
  criteria,
  onChange,
  hint,
  error,
  optional = false,
}: {
  criteria: string[];
  onChange: (next: string[]) => void;
  hint: string;
  error?: string;
  optional?: boolean;
}) {
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="text-label text-ink">
        Acceptance criteria
        {optional ? (
          <>
            <span className="sr-only">,</span> <span className="font-normal text-ink-subtle">optional</span>
          </>
        ) : null}
      </legend>
      <p className="-mt-0.5 text-body-sm text-ink-muted">{hint}</p>
      <ol className="flex flex-col gap-2">
        {criteria.map((criterion, index) => (
          <li key={index} className="flex items-center gap-2">
            <Input
              aria-label={`Criterion ${index + 1}`}
              value={criterion}
              onChange={(e) => onChange(criteria.map((c, i) => (i === index ? e.target.value : c)))}
              placeholder={index === 0 ? "For example: Only invited people can join" : "Another criterion"}
            />
            <Button
              size="icon"
              variant="ghost"
              aria-label={`Remove criterion ${index + 1}`}
              disabled={criteria.length === 1}
              onClick={() => onChange(criteria.filter((_, i) => i !== index))}
            >
              <X aria-hidden="true" />
            </Button>
          </li>
        ))}
      </ol>
      <Button size="sm" variant="ghost" className="self-start" onClick={() => onChange([...criteria, ""])}>
        <Plus aria-hidden="true" />
        Add a criterion
      </Button>
      {error ? <p className="text-body-sm text-danger-ink">{error}</p> : null}
    </fieldset>
  );
}

/** The two optional questions that keep an epic to something a person would notice (0.52.0). */
export function ScopeFields({ values, onChange }: { values: ScopeValues; onChange: (next: ScopeValues) => void }) {
  return (
    <>
      <Field label={FOR_LABEL} hint="The people whose work changes, such as operations leads or new members." optional>
        <Input value={values.for} onChange={(e) => onChange({ ...values, for: e.target.value })} placeholder="For example, Operations leads" />
      </Field>
      <Field label={DEMO_LABEL} hint="One thing you could show someone, in a sentence." optional>
        <Input
          value={values.demo}
          onChange={(e) => onChange({ ...values, demo: e.target.value })}
          placeholder="For example, An operating reg written as a rule and checked"
        />
      </Field>
    </>
  );
}
