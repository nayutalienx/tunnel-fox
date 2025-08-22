package bot

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/hexops/gotextdiff"
	"github.com/hexops/gotextdiff/myers"
	"github.com/hexops/gotextdiff/span"
)

// TFSClient represents a client for the TFS API
type TFSClient struct {
	username string
	password string
	baseURL  string
}

// PullRequestInfo represents information about a TFS pull request
type PullRequestInfo struct {
	ID            int    `json:"pullRequestId"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	Status        string `json:"status"`
	CreationDate  string `json:"creationDate"`
	SourceRefName string `json:"sourceRefName"`
	TargetRefName string `json:"targetRefName"`
	Repository    struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"repository"`
}

// PullRequestChange represents a changed file in a pull request
type PullRequestChange struct {
	Item struct {
		Path string `json:"path"`
	} `json:"item"`
	Content string `json:"content,omitempty"`
}

// PullRequestComment represents a comment in a TFS pull request
type PullRequestComment struct {
	ID          int    `json:"id"`
	Content     string `json:"content"`
	Author      string `json:"author"`
	PublishDate string `json:"publishedDate"`
	IsDeleted   bool   `json:"isDeleted"`
}

// PullRequestThread represents a comment thread in a TFS pull request
type PullRequestThread struct {
	ID         int                  `json:"id"`
	Status     string               `json:"status"` // active, fixed, wontFix, closed, byDesign, pending
	IsResolved bool                 // derived from status
	Comments   []PullRequestComment `json:"comments"`
}

// CommitInfo represents information about a TFS commit
type CommitInfo struct {
	ID     string `json:"commitId"`
	Author struct {
		Name  string `json:"name"`
		Email string `json:"email"`
		Date  string `json:"date"`
	} `json:"author"`
	Committer struct {
		Name  string `json:"name"`
		Email string `json:"email"`
		Date  string `json:"date"`
	} `json:"committer"`
	Comment   string `json:"comment"`
	URL       string `json:"url"`
	RemoteURL string `json:"remoteUrl"`
}

// NewTFSClient creates a new TFS API client
func NewTFSClient(username, password, baseURL string) *TFSClient {
	return &TFSClient{
		username: username,
		password: password,
		baseURL:  baseURL,
	}
}

// GetPullRequestInfo retrieves information about a pull request from TFS
func (c *TFSClient) GetPullRequestInfo(project, repo, prID string) (*PullRequestInfo, error) {
	// Create the API URL for pull request
	apiURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullRequests/%s?api-version=6.0",
		c.baseURL, project, repo, prID)

	// Create HTTP request with authentication
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("error creating request: %w", err)
	}

	// Set headers and authentication
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+c.basicAuth())

	// Send the request
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error sending request: %w", err)
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("TFS API error (status %d): %s", resp.StatusCode, string(body))
	}

	// Parse response
	var prInfo PullRequestInfo
	if err := json.NewDecoder(resp.Body).Decode(&prInfo); err != nil {
		return nil, fmt.Errorf("error parsing response: %w", err)
	}

	return &prInfo, nil
}

// CheckPullRequestApproved checks if a pull request has been approved
func (c *TFSClient) CheckPullRequestApproved(project, repo, prID string) (bool, error) {
	// Create the API URL for pull request reviewers
	apiURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullRequests/%s/reviewers?api-version=6.0",
		c.baseURL, project, repo, prID)

	// Create HTTP request with authentication
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return false, fmt.Errorf("error creating request: %w", err)
	}

	// Set headers and authentication
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+c.basicAuth())

	// Send the request
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return false, fmt.Errorf("error sending request: %w", err)
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return false, fmt.Errorf("TFS API error (status %d): %s", resp.StatusCode, string(body))
	}

	// Parse response
	var reviewersResponse struct {
		Count int `json:"count"`
		Value []struct {
			Vote int `json:"vote"`
		} `json:"value"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&reviewersResponse); err != nil {
		return false, fmt.Errorf("error parsing response: %w", err)
	}

	// Check if any reviewer approved the PR (vote 10 means approved)
	for _, reviewer := range reviewersResponse.Value {
		if reviewer.Vote == 10 {
			return true, nil
		}
	}

	return false, nil
}

// GetPullRequestChanges retrieves the file changes in a pull request
func (c *TFSClient) GetPullRequestChanges(project, repo, prID string) ([]PullRequestChange, error) {
	prInfo, err := c.GetPullRequestInfo(project, repo, prID)
	if err != nil {
		return nil, err
	}

	// Extract branch names from the references (removing the 'refs/heads/' prefix)
	sourceRefName := strings.TrimPrefix(prInfo.SourceRefName, "refs/heads/")
	targetRefName := strings.TrimPrefix(prInfo.TargetRefName, "refs/heads/")

	// Create the API URL for getting diffs between branches
	apiURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/diffs/commits?baseVersion=%s&targetVersion=%s&api-version=6.0",
		c.baseURL, project, repo, targetRefName, sourceRefName) // Target is base, source is target version (PR changes)

	// Create HTTP request with authentication
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("error creating request for diff: %w", err)
	}

	// Set headers and authentication
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+c.basicAuth())

	// Send the request
	client := &http.Client{Timeout: 30 * time.Second} // Longer timeout for potentially large diffs
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error sending diff request: %w", err)
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("TFS API error (status %d): %s", resp.StatusCode, string(body))
	}

	// Parse response
	var diffResponse struct {
		AllChangesIncluded bool `json:"allChangesIncluded"`
		ChangeCounts       struct {
			Add  int `json:"Add"`
			Edit int `json:"Edit"`
		} `json:"changeCounts"`
		Changes []struct {
			Item struct {
				GitObjectType string `json:"gitObjectType"`
				CommitID      string `json:"commitId"`
				Path          string `json:"path"`
				IsFolder      bool   `json:"isFolder"`
				URL           string `json:"url"`
			} `json:"item"`
			ChangeType string `json:"changeType"`
		} `json:"changes"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&diffResponse); err != nil {
		return nil, fmt.Errorf("error parsing diff response: %w", err)
	}

	// Convert the API response to our PullRequestChange structure
	result := make([]PullRequestChange, 0, len(diffResponse.Changes))

	for _, change := range diffResponse.Changes {
		// Skip folders, we're only interested in files
		if change.Item.IsFolder {
			continue
		}

		prChange := PullRequestChange{
			Item: struct {
				Path string `json:"path"`
			}{
				Path: change.Item.Path,
			},
		}

		if strings.EqualFold(change.ChangeType, "edit") {

			text1, _ := c.getFileContent(project, repo, targetRefName, change.Item.Path)
			text2, _ := c.getFileContent(project, repo, sourceRefName, change.Item.Path)

			toUri := sourceRefName + "/" + change.Item.Path
			fromUri := targetRefName + "/" + change.Item.Path

			edits := myers.ComputeEdits(span.URIFromPath(fromUri), text1, text2)
			diff := fmt.Sprint(gotextdiff.ToUnified(fromUri, toUri, text1, edits))

			prChange.Content = diff
		}

		// For added files, fetch the content
		if strings.EqualFold(change.ChangeType, "add") {
			content, err := c.getFileContent(project, repo, sourceRefName, change.Item.Path)
			if err != nil {
				// Log the error but continue processing other files
				fmt.Printf("Error getting content for %s: %v\n", change.Item.Path, err)
			} else {
				prChange.Content = content
			}
		}

		result = append(result, prChange)
	}

	return result, nil
}

// getFileContent gets the content of a file from a specific branch
func (c *TFSClient) getFileContent(project, repo, branch, filePath string) (string, error) {
	// API URL for getting file content
	apiURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/items?path=%s&versionType=branch&version=%s&api-version=6.0",
		c.baseURL, project, repo, filePath, branch)

	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return "", fmt.Errorf("error creating request for file content: %w", err)
	}

	req.Header.Set("Authorization", "Basic "+c.basicAuth())

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("error sending file content request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("TFS API error (status %d): %s", resp.StatusCode, string(body))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("error reading file content response: %w", err)
	}

	return string(body), nil
}

// AddPullRequestComment adds a comment to a pull request
func (c *TFSClient) AddPullRequestComment(project, repo, prID, comment string) (string, error) {
	apiURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullRequests/%s/threads?api-version=6.0",
		c.baseURL, project, repo, prID)

	// Create the comment thread payload
	payload := map[string]interface{}{
		"comments": []map[string]string{
			{
				"content": comment,
			},
		},
		"status": "active",
	}

	jsonData, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("error marshaling comment data: %w", err)
	}

	req, err := http.NewRequest("POST", apiURL, bytes.NewBuffer(jsonData))
	if err != nil {
		return "", fmt.Errorf("error creating request for adding comment: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+c.basicAuth())

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("error sending request for adding comment: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("TFS API error (status %d): %s", resp.StatusCode, string(body))
	}

	// Parse the response to get the comment thread ID
	var responseData struct {
		ID int `json:"id"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&responseData); err != nil {
		return "", fmt.Errorf("error parsing comment response: %w", err)
	}

	return fmt.Sprintf("%d", responseData.ID), nil
}

// GetPullRequestComments retrieves all comments from a pull request with their resolution status
func (c *TFSClient) GetPullRequestComments(project, repo, prID string) ([]PullRequestThread, error) {
	// Create the API URL for pull request threads (comments)
	apiURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/pullRequests/%s/threads?api-version=6.0",
		c.baseURL, project, repo, prID)

	// Create HTTP request with authentication
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("error creating request for comments: %w", err)
	}

	// Set headers and authentication
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+c.basicAuth())

	// Send the request
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error sending request for comments: %w", err)
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("TFS API error (status %d): %s", resp.StatusCode, string(body))
	}

	// Parse response
	var threadsResponse struct {
		Count int `json:"count"`
		Value []struct {
			ID       int    `json:"id"`
			Status   string `json:"status"`
			Comments []struct {
				ID            int    `json:"id"`
				Content       string `json:"content"`
				PublishedDate string `json:"publishedDate"`
				IsDeleted     bool   `json:"isDeleted"`
				Author        struct {
					DisplayName string `json:"displayName"`
				} `json:"author"`
			} `json:"comments"`
		} `json:"value"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&threadsResponse); err != nil {
		return nil, fmt.Errorf("error parsing comments response: %w", err)
	}

	// Convert the API response to our PullRequestThread structure
	result := make([]PullRequestThread, 0, len(threadsResponse.Value))

	for _, thread := range threadsResponse.Value {
		// Skip system threads from Microsoft.TeamFoundation.System
		hasSystemComments := false
		for _, comment := range thread.Comments {
			if comment.Author.DisplayName == "Microsoft.TeamFoundation.System" {
				hasSystemComments = true
				break
			}
		}
		if hasSystemComments {
			continue
		}

		prThread := PullRequestThread{
			ID:     thread.ID,
			Status: thread.Status,
			IsResolved: thread.Status == "fixed" ||
				thread.Status == "closed" ||
				thread.Status == "byDesign" ||
				thread.Status == "wontFix",
		}

		// Convert comments
		for _, comment := range thread.Comments {
			prComment := PullRequestComment{
				ID:          comment.ID,
				Content:     comment.Content,
				Author:      comment.Author.DisplayName,
				PublishDate: comment.PublishedDate,
				IsDeleted:   comment.IsDeleted,
			}
			prThread.Comments = append(prThread.Comments, prComment)
		}

		result = append(result, prThread)
	}

	return result, nil
}

// GetLastCommit retrieves the last commit from a specific branch in TFS
func (c *TFSClient) GetLastCommit(project, repo, branch string) (*CommitInfo, error) {
	// Create the API URL for getting commits
	apiURL := fmt.Sprintf("%s/%s/_apis/git/repositories/%s/commits?searchCriteria.itemVersion.version=%s&searchCriteria.itemVersion.versionType=branch&$top=1&api-version=6.0",
		c.baseURL, project, repo, branch)

	// Create HTTP request with authentication
	req, err := http.NewRequest("GET", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("error creating request for last commit: %w", err)
	}

	// Set headers and authentication
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Basic "+c.basicAuth())

	// Send the request
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("error sending request for last commit: %w", err)
	}
	defer resp.Body.Close()

	// Check response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("TFS API error (status %d): %s", resp.StatusCode, string(body))
	}

	// Parse response
	var commitsResponse struct {
		Count int          `json:"count"`
		Value []CommitInfo `json:"value"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&commitsResponse); err != nil {
		return nil, fmt.Errorf("error parsing commits response: %w", err)
	}

	// Check if any commits were found
	if commitsResponse.Count == 0 || len(commitsResponse.Value) == 0 {
		return nil, fmt.Errorf("no commits found for branch %s in repository %s", branch, repo)
	}

	// Return the first (most recent) commit
	return &commitsResponse.Value[0], nil
}

// basicAuth returns the base64 encoded username:password for Basic Auth
func (c *TFSClient) basicAuth() string {
	auth := c.username + ":" + c.password
	return base64.StdEncoding.EncodeToString([]byte(auth))
}
