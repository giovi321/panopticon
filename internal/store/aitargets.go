package store

// AddSpend adds one run and its cost and tokens to a target's day for a task.
func (s *Store) AddSpend(day, targetID, task string, usd float64, tokensIn, tokensOut int64) error {
	_, err := s.db.Exec(`INSERT INTO ai_spend (day, target_id, task, usd, runs, tokens_in, tokens_out) VALUES (?, ?, ?, ?, 1, ?, ?)
		ON CONFLICT (day, target_id, task) DO UPDATE SET usd = usd + excluded.usd, runs = runs + 1,
		tokens_in = tokens_in + excluded.tokens_in, tokens_out = tokens_out + excluded.tokens_out`,
		day, targetID, task, usd, tokensIn, tokensOut)
	return err
}

// SpendDay is a target's spend on a day in USD: the total over all tasks and
// the share of each task. A day without spend gives 0 and an empty map.
func (s *Store) SpendDay(day, targetID string) (total float64, byTask map[string]float64, err error) {
	byTask = map[string]float64{}
	rows, err := s.db.Query(`SELECT task, usd FROM ai_spend WHERE day = ? AND target_id = ? ORDER BY task`, day, targetID)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var task string
		var usd float64
		if err := rows.Scan(&task, &usd); err != nil {
			return 0, nil, err
		}
		byTask[task] = usd
		total += usd
	}
	return total, byTask, rows.Err()
}
