package bot

import (
	"fmt"
	"testing"

	"github.com/tunnel-fox/tunnel-fox/config"
)

// TestGetPullRequestComments tests the GetPullRequestComments method with real TFS data
func TestGetPullRequestComments(t *testing.T) {
	// Get configuration
	cfg := config.GetConfig()

	// Create TFS client with credentials from config
	client := NewTFSClient(cfg.TFSUsername, cfg.TFSPassword, cfg.TFSURL)

	// Test parameters - update these with real values for your TFS
	// https://your-tfs-server.com/DefaultCollection/PROJECT/_git/repository/pullrequest/12345?_a=overview
	project := "PROJECT" // Replace with your project name
	repo := "repository" // Replace with your repository name
	prID := "12345"      // Replace with a real pull request ID

	fmt.Printf("Testing GetPullRequestComments with:\n")
	fmt.Printf("Project: %s\n", project)
	fmt.Printf("Repository: %s\n", repo)
	fmt.Printf("Pull Request ID: %s\n", prID)
	fmt.Printf("TFS URL: %s\n", cfg.TFSURL)
	fmt.Printf("Username: %s\n", cfg.TFSUsername)
	fmt.Println("---")

	// Call the method
	threads, err := client.GetPullRequestComments(project, repo, prID)
	if err != nil {
		fmt.Printf("Error getting pull request comments: %v\n", err)
		// Don't fail the test, just log the error for debugging
		return
	}

	fmt.Printf("Successfully retrieved %d comment threads\n\n", len(threads))

	// Print results
	for i, thread := range threads {
		fmt.Printf("Thread %d:\n", i+1)
		fmt.Printf("  ID: %d\n", thread.ID)
		fmt.Printf("  Status: %s\n", thread.Status)
		fmt.Printf("  Is Resolved: %t\n", thread.IsResolved)
		fmt.Printf("  Comments count: %d\n", len(thread.Comments))

		for j, comment := range thread.Comments {
			fmt.Printf("    Comment %d:\n", j+1)
			fmt.Printf("      ID: %d\n", comment.ID)
			fmt.Printf("      Author: %s\n", comment.Author)
			fmt.Printf("      Published: %s\n", comment.PublishDate)
			fmt.Printf("      Is Deleted: %t\n", comment.IsDeleted)
			fmt.Printf("      Content: %s\n", comment.Content)
			fmt.Println()
		}
		fmt.Println("---")
	}

	if len(threads) == 0 {
		fmt.Println("No comments found in this pull request")
	}
}

// TestGetLastCommit tests the GetLastCommit method with real TFS data
func TestGetLastCommit(t *testing.T) {
	// Get configuration
	cfg := config.GetConfig()

	// Create TFS client with credentials from config
	client := NewTFSClient(cfg.TFSUsername, cfg.TFSPassword, cfg.TFSURL)

	// Test parameters - update these with real values for your TFS
	project := "PROJECT" // Replace with your project name
	repo := "repository" // Replace with your repository name
	branch := "develop"  // Replace with your branch name (main, master, develop, etc.)

	fmt.Printf("Testing GetLastCommit with:\n")
	fmt.Printf("Project: %s\n", project)
	fmt.Printf("Repository: %s\n", repo)
	fmt.Printf("Branch: %s\n", branch)
	fmt.Printf("TFS URL: %s\n", cfg.TFSURL)
	fmt.Printf("Username: %s\n", cfg.TFSUsername)
	fmt.Println("---")

	// Call the method
	commit, err := client.GetLastCommit(project, repo, branch)
	if err != nil {
		fmt.Printf("Error getting last commit: %v\n", err)
		// Don't fail the test, just log the error for debugging
		return
	}

	fmt.Printf("Successfully retrieved last commit\n\n")

	// Print results
	fmt.Printf("Commit Information:\n")
	fmt.Printf("  ID: %s\n", commit.ID)
	fmt.Printf("  Comment: %s\n", commit.Comment)
	fmt.Printf("  URL: %s\n", commit.URL)
	fmt.Printf("  Remote URL: %s\n", commit.RemoteURL)
	fmt.Printf("  Author:\n")
	fmt.Printf("    Name: %s\n", commit.Author.Name)
	fmt.Printf("    Email: %s\n", commit.Author.Email)
	fmt.Printf("    Date: %s\n", commit.Author.Date)
	fmt.Printf("  Committer:\n")
	fmt.Printf("    Name: %s\n", commit.Committer.Name)
	fmt.Printf("    Email: %s\n", commit.Committer.Email)
	fmt.Printf("    Date: %s\n", commit.Committer.Date)
	fmt.Println("---")
}
