package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"ocm/internal/model"
)

type Store struct {
	db *sql.DB
}

type LatestMetricValue struct {
	ServiceID int64
	Value     float64
	Timestamp time.Time
}

type AIInsightRecord struct {
	ServiceID     int64
	RunTimestamp  time.Time
	Kind          string
	Model         string
	PromptVersion string
	InputHash     string
	OutputJSON    string
	CreatedAt     time.Time
}

func New(db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, fmt.Errorf("db is nil")
	}
	return &Store{db: db}, nil
}

func (s *Store) Migrate(ctx context.Context) error {
	stmts := []string{
		`PRAGMA foreign_keys = ON;`,
		`CREATE TABLE IF NOT EXISTS services(
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			repository TEXT NOT NULL,
			UNIQUE(name, repository)
		);`,
		`CREATE TABLE IF NOT EXISTS metrics(
			id INTEGER PRIMARY KEY,
			service_id INTEGER NOT NULL,
			metric_type TEXT NOT NULL,
			metric_value REAL NOT NULL,
			timestamp TEXT NOT NULL,
			FOREIGN KEY(service_id) REFERENCES services(id)
		);`,
		`CREATE TABLE IF NOT EXISTS composite_scores(
			id INTEGER PRIMARY KEY,
			service_id INTEGER NOT NULL,
			ocm_score REAL NOT NULL,
			timestamp TEXT NOT NULL,
			FOREIGN KEY(service_id) REFERENCES services(id)
		);`,
		`CREATE TABLE IF NOT EXISTS metric_evidence(
			id INTEGER PRIMARY KEY,
			service_id INTEGER NOT NULL,
			metric_type TEXT NOT NULL,
			component TEXT NOT NULL,
			evidence_key TEXT,
			evidence_value TEXT,
			source_path TEXT NOT NULL DEFAULT '',
			manifest_kind TEXT,
			manifest_name TEXT,
			timestamp TEXT NOT NULL,
			FOREIGN KEY(service_id) REFERENCES services(id)
		);`,
		`CREATE TABLE IF NOT EXISTS ai_insights(
			id INTEGER PRIMARY KEY,
			service_id INTEGER NOT NULL,
			run_timestamp TEXT NOT NULL,
			kind TEXT NOT NULL,
			model TEXT NOT NULL,
			prompt_version TEXT NOT NULL,
			input_hash TEXT NOT NULL,
			output_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			FOREIGN KEY(service_id) REFERENCES services(id)
		);`,
		`CREATE INDEX IF NOT EXISTS idx_evidence_service_metric_time ON metric_evidence(service_id, metric_type, timestamp);`,
		`CREATE INDEX IF NOT EXISTS idx_metrics_service_time ON metrics(service_id, timestamp);`,
		`CREATE INDEX IF NOT EXISTS idx_scores_service_time ON composite_scores(service_id, timestamp);`,
		`CREATE INDEX IF NOT EXISTS idx_ai_insights_lookup ON ai_insights(service_id, run_timestamp, kind);`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_insights_dedupe ON ai_insights(service_id, run_timestamp, kind, model, prompt_version, input_hash);`,
	}
	for _, st := range stmts {
		if _, err := s.db.ExecContext(ctx, st); err != nil {
			return err
		}
	}
	return nil
}

type SaveRunInput struct {
	RunAt    time.Time
	Services []model.AnalysisServiceResult
}

func (s *Store) SaveRun(ctx context.Context, in SaveRunInput) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for _, svc := range in.Services {
		serviceID, err := upsertService(ctx, tx, svc.Name, svc.Repository)
		if err != nil {
			return err
		}
		for mt, val := range svc.Metrics {
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO metrics(service_id, metric_type, metric_value, timestamp) VALUES(?,?,?,?)`,
				serviceID, string(mt), val, in.RunAt.UTC().Format(time.RFC3339Nano)); err != nil {
				return err
			}
		}
		for mt, items := range svc.Evidence {
			for _, ev := range items {
				if _, err := tx.ExecContext(ctx,
					`INSERT INTO metric_evidence(service_id, metric_type, component, evidence_key, evidence_value, source_path, manifest_kind, manifest_name, timestamp)
					 VALUES(?,?,?,?,?,?,?,?,?)`,
					serviceID,
					string(mt),
					ev.Component,
					ev.Key,
					ev.Value,
					ev.SourcePath,
					ev.ManifestKind,
					ev.ManifestName,
					in.RunAt.UTC().Format(time.RFC3339Nano),
				); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO composite_scores(service_id, ocm_score, timestamp) VALUES(?,?,?)`,
			serviceID, svc.Score, in.RunAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (s *Store) ListEvidenceLatest(ctx context.Context, serviceID int64, metricType model.MetricType) ([]model.EvidenceItem, error) {
	var latestTS sql.NullString
	if err := s.db.QueryRowContext(ctx,
		`SELECT MAX(timestamp) FROM metric_evidence WHERE service_id=? AND metric_type=?`,
		serviceID, string(metricType)).Scan(&latestTS); err != nil {
		return nil, err
	}
	if !latestTS.Valid || latestTS.String == "" {
		return []model.EvidenceItem{}, nil
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT metric_type, component, evidence_key, evidence_value, source_path, manifest_kind, manifest_name
		 FROM metric_evidence
		 WHERE service_id=? AND metric_type=? AND timestamp=?
		 ORDER BY id ASC`,
		serviceID, string(metricType), latestTS.String)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.EvidenceItem
	for rows.Next() {
		var (
			mt, comp      string
			key, val, src sql.NullString
			kind, name    sql.NullString
		)
		if err := rows.Scan(&mt, &comp, &key, &val, &src, &kind, &name); err != nil {
			return nil, err
		}
		out = append(out, model.EvidenceItem{
			MetricType:   model.MetricType(mt),
			Component:    comp,
			Key:          key.String,
			Value:        val.String,
			SourcePath:   src.String,
			ManifestKind: kind.String,
			ManifestName: name.String,
		})
	}
	return out, rows.Err()
}

func upsertService(ctx context.Context, tx *sql.Tx, name, repo string) (int64, error) {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO services(name, repository) VALUES(?,?) ON CONFLICT(name, repository) DO NOTHING`,
		name, repo); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM services WHERE name=? AND repository=?`, name, repo).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

func (s *Store) ListServices(ctx context.Context) ([]model.Service, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, repository FROM services ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Service
	for rows.Next() {
		var svc model.Service
		if err := rows.Scan(&svc.ID, &svc.Name, &svc.Repository); err != nil {
			return nil, err
		}
		out = append(out, svc)
	}
	return out, rows.Err()
}

func (s *Store) GetService(ctx context.Context, serviceID int64) (model.Service, error) {
	var svc model.Service
	if err := s.db.QueryRowContext(ctx, `SELECT id, name, repository FROM services WHERE id=?`, serviceID).
		Scan(&svc.ID, &svc.Name, &svc.Repository); err != nil {
		return model.Service{}, err
	}
	return svc, nil
}

func (s *Store) GetLatestMetricValue(ctx context.Context, serviceID int64, metricType model.MetricType) (model.MetricPoint, bool, error) {
	var (
		mt string
		v  float64
		ts string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT metric_type, metric_value, timestamp
		 FROM metrics
		 WHERE service_id=? AND metric_type=?
		 ORDER BY timestamp DESC
		 LIMIT 1`,
		serviceID, string(metricType),
	).Scan(&mt, &v, &ts)
	if err != nil {
		if err == sql.ErrNoRows {
			return model.MetricPoint{}, false, nil
		}
		return model.MetricPoint{}, false, err
	}
	pt, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return model.MetricPoint{}, false, err
	}
	return model.MetricPoint{MetricType: model.MetricType(mt), Value: v, Timestamp: pt}, true, nil
}

func (s *Store) GetLatestMetricValues(ctx context.Context, metricType model.MetricType) ([]LatestMetricValue, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.service_id, m.metric_value, m.timestamp
		 FROM metrics m
		 JOIN (
		 	SELECT service_id, MAX(timestamp) AS max_ts
		 	FROM metrics
		 	WHERE metric_type=?
		 	GROUP BY service_id
		 ) latest
		   ON latest.service_id = m.service_id AND latest.max_ts = m.timestamp
		 WHERE m.metric_type=?
		 ORDER BY m.service_id ASC`,
		string(metricType), string(metricType))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LatestMetricValue
	for rows.Next() {
		var (
			item LatestMetricValue
			ts   string
		)
		if err := rows.Scan(&item.ServiceID, &item.Value, &ts); err != nil {
			return nil, err
		}
		item.Timestamp, err = time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetMetricSeries(ctx context.Context, serviceID int64, metricType model.MetricType) ([]model.MetricPoint, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT metric_type, metric_value, timestamp FROM metrics WHERE service_id=? AND metric_type=? ORDER BY timestamp ASC`,
		serviceID, string(metricType))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.MetricPoint
	for rows.Next() {
		var (
			mt string
			v  float64
			ts string
		)
		if err := rows.Scan(&mt, &v, &ts); err != nil {
			return nil, err
		}
		pt, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return nil, err
		}
		out = append(out, model.MetricPoint{MetricType: model.MetricType(mt), Value: v, Timestamp: pt})
	}
	return out, rows.Err()
}

// GetMetricTail returns up to the last N points for a metric series.
// Points are returned in chronological (ascending) order.
func (s *Store) GetMetricTail(ctx context.Context, serviceID int64, metricType model.MetricType, limit int) ([]model.MetricPoint, error) {
	if limit <= 0 {
		return []model.MetricPoint{}, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT metric_type, metric_value, timestamp
		 FROM metrics
		 WHERE service_id=? AND metric_type=?
		 ORDER BY timestamp DESC
		 LIMIT ?`,
		serviceID, string(metricType), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rev []model.MetricPoint
	for rows.Next() {
		var (
			mt string
			v  float64
			ts string
		)
		if err := rows.Scan(&mt, &v, &ts); err != nil {
			return nil, err
		}
		pt, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return nil, err
		}
		rev = append(rev, model.MetricPoint{MetricType: model.MetricType(mt), Value: v, Timestamp: pt})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Reverse into ascending time order.
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev, nil
}

func (s *Store) GetScoreSeries(ctx context.Context, serviceID int64) ([]model.ScorePoint, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT ocm_score, timestamp FROM composite_scores WHERE service_id=? ORDER BY timestamp ASC`,
		serviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.ScorePoint
	for rows.Next() {
		var (
			score float64
			ts    string
		)
		if err := rows.Scan(&score, &ts); err != nil {
			return nil, err
		}
		pt, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return nil, err
		}
		out = append(out, model.ScorePoint{Score: score, Timestamp: pt})
	}
	return out, rows.Err()
}

func (s *Store) GetLatestScore(ctx context.Context, serviceID int64) (model.ScorePoint, bool, error) {
	var (
		score float64
		ts    string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT ocm_score, timestamp
		 FROM composite_scores
		 WHERE service_id=?
		 ORDER BY timestamp DESC
		 LIMIT 1`,
		serviceID,
	).Scan(&score, &ts)
	if err != nil {
		if err == sql.ErrNoRows {
			return model.ScorePoint{}, false, nil
		}
		return model.ScorePoint{}, false, err
	}
	pt, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return model.ScorePoint{}, false, err
	}
	return model.ScorePoint{Score: score, Timestamp: pt}, true, nil
}

// GetScoreTail returns up to the last N points for a service score series.
// Points are returned in chronological (ascending) order.
func (s *Store) GetScoreTail(ctx context.Context, serviceID int64, limit int) ([]model.ScorePoint, error) {
	if limit <= 0 {
		return []model.ScorePoint{}, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT ocm_score, timestamp
		 FROM composite_scores
		 WHERE service_id=?
		 ORDER BY timestamp DESC
		 LIMIT ?`,
		serviceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rev []model.ScorePoint
	for rows.Next() {
		var (
			score float64
			ts    string
		)
		if err := rows.Scan(&score, &ts); err != nil {
			return nil, err
		}
		pt, err := time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return nil, err
		}
		rev = append(rev, model.ScorePoint{Score: score, Timestamp: pt})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Reverse into ascending time order.
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev, nil
}

func (s *Store) GetAIInsight(ctx context.Context, serviceID int64, runAt time.Time, kind string) (*AIInsightRecord, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT service_id, run_timestamp, kind, model, prompt_version, input_hash, output_json, created_at
		 FROM ai_insights
		 WHERE service_id=? AND run_timestamp=? AND kind=?
		 ORDER BY created_at DESC
		 LIMIT 1`,
		serviceID, runAt.UTC().Format(time.RFC3339Nano), kind)
	return scanAIInsight(row)
}

// GetAIInsightForModel returns the most recent cached insight produced by a
// specific model, so a feature pointed at a new model does not display another
// model's output.
func (s *Store) GetAIInsightForModel(ctx context.Context, serviceID int64, runAt time.Time, kind, modelName string) (*AIInsightRecord, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT service_id, run_timestamp, kind, model, prompt_version, input_hash, output_json, created_at
		 FROM ai_insights
		 WHERE service_id=? AND run_timestamp=? AND kind=? AND model=?
		 ORDER BY created_at DESC
		 LIMIT 1`,
		serviceID, runAt.UTC().Format(time.RFC3339Nano), kind, modelName)
	return scanAIInsight(row)
}

func (s *Store) GetAIInsightByFingerprint(ctx context.Context, serviceID int64, runAt time.Time, kind, modelName, promptVersion, inputHash string) (*AIInsightRecord, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT service_id, run_timestamp, kind, model, prompt_version, input_hash, output_json, created_at
		 FROM ai_insights
		 WHERE service_id=? AND run_timestamp=? AND kind=? AND model=? AND prompt_version=? AND input_hash=?
		 LIMIT 1`,
		serviceID, runAt.UTC().Format(time.RFC3339Nano), kind, modelName, promptVersion, inputHash)
	return scanAIInsight(row)
}

func (s *Store) SaveAIInsight(ctx context.Context, rec AIInsightRecord) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO ai_insights(service_id, run_timestamp, kind, model, prompt_version, input_hash, output_json, created_at)
		 VALUES(?,?,?,?,?,?,?,?)
		 ON CONFLICT(service_id, run_timestamp, kind, model, prompt_version, input_hash) DO NOTHING`,
		rec.ServiceID,
		rec.RunTimestamp.UTC().Format(time.RFC3339Nano),
		rec.Kind,
		rec.Model,
		rec.PromptVersion,
		rec.InputHash,
		rec.OutputJSON,
		rec.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func scanAIInsight(row interface{ Scan(dest ...any) error }) (*AIInsightRecord, error) {
	var (
		rec       AIInsightRecord
		runTS     string
		createdAt string
	)
	err := row.Scan(
		&rec.ServiceID,
		&runTS,
		&rec.Kind,
		&rec.Model,
		&rec.PromptVersion,
		&rec.InputHash,
		&rec.OutputJSON,
		&createdAt,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	rec.RunTimestamp, err = time.Parse(time.RFC3339Nano, runTS)
	if err != nil {
		return nil, err
	}
	rec.CreatedAt, err = time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return nil, err
	}
	return &rec, nil
}
