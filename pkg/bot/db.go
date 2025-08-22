package bot

import (
	"database/sql"
	"os"
	"path/filepath"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

// PR statuses
const (
	PR_STATUS_PENDING  = "PENDING"
	PR_STATUS_APPROVED = "APPROVED"
)

// PullRequest represents a pull request in the database
type PullRequest struct {
	ID          int64
	URL         string
	Title       string
	ProjectName string
	RepoName    string
	PRID        string
	Status      string
	ChatID      int64
	CreatedAt   time.Time
	LastChecked time.Time
}

// AIReview represents an AI-reviewed pull request
type AIReview struct {
	ID          int64
	URL         string
	Title       string
	ProjectName string
	RepoName    string
	PRID        string
	ChatID      int64
	ReviewedAt  time.Time
}

// DBManager handles database operations
type DBManager struct {
	db *sql.DB
}

// NewDBManager creates a new database manager
func NewDBManager(dbPath string) (*DBManager, error) {
	// Ensure directory exists
	dir := filepath.Dir(dbPath)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, err
		}
	}

	// Open the database
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		return nil, err
	}

	manager := &DBManager{db: db}
	if err := manager.initDB(); err != nil {
		db.Close()
		return nil, err
	}

	return manager, nil
}

// initDB initializes the database schema if it doesn't exist
func (m *DBManager) initDB() error {
	createTable := `
	CREATE TABLE IF NOT EXISTS pull_requests (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		url TEXT NOT NULL,
		title TEXT NOT NULL,
		project_name TEXT NOT NULL,
		repo_name TEXT NOT NULL,
		pr_id TEXT NOT NULL,
		status TEXT NOT NULL,
		chat_id INTEGER NOT NULL,
		created_at TIMESTAMP NOT NULL,
		last_checked TIMESTAMP NOT NULL
	);
	
	CREATE TABLE IF NOT EXISTS ai_reviews (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		url TEXT NOT NULL UNIQUE,
		title TEXT NOT NULL,
		project_name TEXT NOT NULL,
		repo_name TEXT NOT NULL,
		pr_id TEXT NOT NULL,
		chat_id INTEGER NOT NULL,
		reviewed_at TIMESTAMP NOT NULL
	);
	`

	_, err := m.db.Exec(createTable)
	return err
}

// SavePullRequest saves a pull request to the database
func (m *DBManager) SavePullRequest(pr *PullRequest) error {
	query := `
	INSERT INTO pull_requests 
	(url, title, project_name, repo_name, pr_id, status, chat_id, created_at, last_checked) 
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	_, err := m.db.Exec(
		query,
		pr.URL,
		pr.Title,
		pr.ProjectName,
		pr.RepoName,
		pr.PRID,
		pr.Status,
		pr.ChatID,
		pr.CreatedAt,
		pr.LastChecked,
	)

	return err
}

// UpdatePullRequestStatus updates the status of a pull request
func (m *DBManager) UpdatePullRequestStatus(id int64, status string) error {
	query := `
	UPDATE pull_requests 
	SET status = ?, last_checked = ? 
	WHERE id = ?
	`

	_, err := m.db.Exec(query, status, time.Now(), id)
	return err
}

// UpdatePullRequestLastChecked updates only the last_checked time of a pull request
func (m *DBManager) UpdatePullRequestLastChecked(id int64, lastChecked time.Time) error {
	query := `
	UPDATE pull_requests 
	SET last_checked = ? 
	WHERE id = ?
	`

	_, err := m.db.Exec(query, lastChecked, id)
	return err
}

// GetPendingPullRequests returns all pull requests with PENDING status
func (m *DBManager) GetPendingPullRequests() ([]PullRequest, error) {
	query := `
	SELECT id, url, title, project_name, repo_name, pr_id, status, chat_id, created_at, last_checked 
	FROM pull_requests 
	WHERE status = ?
	`

	rows, err := m.db.Query(query, PR_STATUS_PENDING)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var prs []PullRequest
	for rows.Next() {
		var pr PullRequest
		var createdAtStr, lastCheckedStr string

		err := rows.Scan(
			&pr.ID,
			&pr.URL,
			&pr.Title,
			&pr.ProjectName,
			&pr.RepoName,
			&pr.PRID,
			&pr.Status,
			&pr.ChatID,
			&createdAtStr,
			&lastCheckedStr,
		)
		if err != nil {
			return nil, err
		}

		pr.CreatedAt, _ = time.Parse(time.RFC3339, createdAtStr)
		pr.LastChecked, _ = time.Parse(time.RFC3339, lastCheckedStr)
		prs = append(prs, pr)
	}

	return prs, rows.Err()
}

// GetPendingPullRequestsByChat returns all pending pull requests for a specific chat
func (m *DBManager) GetPendingPullRequestsByChat(chatID int64) ([]PullRequest, error) {
	query := `
	SELECT id, url, title, project_name, repo_name, pr_id, status, chat_id, created_at, last_checked 
	FROM pull_requests 
	WHERE status = ? AND chat_id = ?
	`

	rows, err := m.db.Query(query, PR_STATUS_PENDING, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var prs []PullRequest
	for rows.Next() {
		var pr PullRequest
		var createdAtStr, lastCheckedStr string

		err := rows.Scan(
			&pr.ID,
			&pr.URL,
			&pr.Title,
			&pr.ProjectName,
			&pr.RepoName,
			&pr.PRID,
			&pr.Status,
			&pr.ChatID,
			&createdAtStr,
			&lastCheckedStr,
		)
		if err != nil {
			return nil, err
		}

		pr.CreatedAt, _ = time.Parse(time.RFC3339, createdAtStr)
		pr.LastChecked, _ = time.Parse(time.RFC3339, lastCheckedStr)
		prs = append(prs, pr)
	}

	return prs, rows.Err()
}

// Close closes the database connection
func (m *DBManager) Close() error {
	return m.db.Close()
}

// SaveAIReview saves an AI-reviewed pull request to the separate ai_reviews table
func (m *DBManager) SaveAIReview(review *AIReview) error {
	query := `
	INSERT INTO ai_reviews 
	(url, title, project_name, repo_name, pr_id, chat_id, reviewed_at) 
	VALUES (?, ?, ?, ?, ?, ?, ?)
	`

	_, err := m.db.Exec(
		query,
		review.URL,
		review.Title,
		review.ProjectName,
		review.RepoName,
		review.PRID,
		review.ChatID,
		review.ReviewedAt,
	)

	return err
}

// CheckAIReviewExists checks if a pull request has already been AI-reviewed
func (m *DBManager) CheckAIReviewExists(url string) (bool, error) {
	query := `
	SELECT COUNT(id) 
	FROM ai_reviews 
	WHERE url = ?
	`

	var count int
	err := m.db.QueryRow(query, url).Scan(&count)
	if err != nil {
		return false, err
	}

	return count > 0, nil
}

// GetAIReviewsByChat returns all AI-reviewed pull requests for a specific chat
func (m *DBManager) GetAIReviewsByChat(chatID int64) ([]AIReview, error) {
	query := `
	SELECT id, url, title, project_name, repo_name, pr_id, chat_id, reviewed_at 
	FROM ai_reviews 
	WHERE chat_id = ?
	ORDER BY reviewed_at DESC
	`

	rows, err := m.db.Query(query, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var reviews []AIReview
	for rows.Next() {
		var review AIReview
		var reviewedAtStr string

		err := rows.Scan(
			&review.ID,
			&review.URL,
			&review.Title,
			&review.ProjectName,
			&review.RepoName,
			&review.PRID,
			&review.ChatID,
			&reviewedAtStr,
		)
		if err != nil {
			return nil, err
		}

		review.ReviewedAt, _ = time.Parse(time.RFC3339, reviewedAtStr)
		reviews = append(reviews, review)
	}

	return reviews, rows.Err()
}

// DeleteAIReview deletes an AI review by ID
func (m *DBManager) DeleteAIReview(id int64) error {
	query := `
	DELETE FROM ai_reviews 
	WHERE pr_id = ?
	`

	_, err := m.db.Exec(query, id)
	return err
}

// DeletePullRequestByPRID removes a pull request from the queue by pr_id
func (m *DBManager) DeletePullRequestByPRID(prID string) error {
	query := `DELETE FROM pull_requests WHERE pr_id = ?`
	_, err := m.db.Exec(query, prID)
	return err
}

// RemoveDuplicatePRs removes duplicate pull requests based on pr_id, keeping only the latest one
func (m *DBManager) RemoveDuplicatePRs() (int, error) {
	// First, find all duplicate pr_ids
	query := `
		SELECT pr_id, COUNT(*) as count 
		FROM pull_requests 
		GROUP BY pr_id 
		HAVING COUNT(*) > 1
	`
	
	rows, err := m.db.Query(query)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	var duplicates []string
	for rows.Next() {
		var prID string
		var count int
		if err := rows.Scan(&prID, &count); err != nil {
			return 0, err
		}
		duplicates = append(duplicates, prID)
	}

	if len(duplicates) == 0 {
		return 0, nil
	}

	// For each duplicate pr_id, keep only the one with the latest created_at
	deletedCount := 0
	for _, prID := range duplicates {
		// Delete all but the latest record for this pr_id
		deleteQuery := `
			DELETE FROM pull_requests 
			WHERE pr_id = ? AND id NOT IN (
				SELECT id FROM pull_requests 
				WHERE pr_id = ? 
				ORDER BY created_at DESC 
				LIMIT 1
			)
		`
		
		result, err := m.db.Exec(deleteQuery, prID, prID)
		if err != nil {
			return deletedCount, err
		}
		
		affected, err := result.RowsAffected()
		if err != nil {
			return deletedCount, err
		}
		
		deletedCount += int(affected)
	}

	return deletedCount, nil
}
