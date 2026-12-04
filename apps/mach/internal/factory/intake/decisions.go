package intake

import (
	"encoding/json/jsontext"

	"mach/internal/store"
)

// RecordAnswers records, under the intake lock, what the ledger keeps of a person's written answers to a ticket's open
// questions (decisions.answers[ticket]: the file's SHA-256, who, from where and when). Grooming trusts the answers file
// only with that digest. Every other entry of decisions is kept as it is. 0.38.1: act.write_answers.
func (l *Line) RecordAnswers(ticket string, entry any) error {
	value, err := store.Marshal(entry)
	if err != nil {
		return err
	}
	return l.Update("decide", func(led *Ledger) error {
		if led.Rest == nil {
			led.Rest = store.Rest{}
		}
		decisions := map[string]jsontext.Value{}
		if raw, ok := led.Rest["decisions"]; ok && store.Unmarshal(raw, &decisions) != nil {
			decisions = map[string]jsontext.Value{}
		}
		answers := map[string]jsontext.Value{}
		if raw, ok := decisions["answers"]; ok && store.Unmarshal(raw, &answers) != nil {
			answers = map[string]jsontext.Value{}
		}
		answers[ticket] = jsontext.Value(value)
		var err error
		if decisions["answers"], err = store.Marshal(answers); err != nil {
			return err
		}
		raw, err := store.Marshal(decisions)
		if err != nil {
			return err
		}
		led.Rest["decisions"] = raw
		return nil
	})
}
