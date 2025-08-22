package jenkins

import (
	"bytes"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"

	"github.com/tunnel-fox/tunnel-fox/config"
)

// JenkinsClient handles interactions with Jenkins via CLI
type JenkinsClient struct {
	config *config.Config
	// Cache for CLI calls that list jobs to speed up repeated queries
	cacheMu  sync.RWMutex
	cliCache map[string]cliCacheEntry
}

// JobInfo represents basic information about a Jenkins job
type JobInfo struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	URL         string `json:"url"`
	Buildable   bool   `json:"buildable"`
	IsFolder    bool   `json:"isFolder"`
	Path        string `json:"path"`
}

// ParameterDefinition represents a parameter for a Jenkins job
type ParameterDefinition struct {
	Name         string
	Type         string
	DefaultValue string
	Description  string
	Choices      []string
}

// Simple cache entry for CLI output
// Used only for list-jobs responses
type cliCacheEntry struct {
	output string
}

// NewJenkinsClient creates a new Jenkins client
func NewJenkinsClient(cfg *config.Config) *JenkinsClient {
	return &JenkinsClient{
		config:   cfg,
		cliCache: make(map[string]cliCacheEntry),
	}
}

// GetJobs returns a list of all available Jenkins jobs at the top level
func (c *JenkinsClient) GetJobs() ([]JobInfo, error) {
	output, err := c.execJenkinsCLI("list-jobs")
	if err != nil {
		return nil, fmt.Errorf("failed to get jobs: %w", err)
	}

	var jobs []JobInfo
	jobNames := strings.Split(strings.TrimSpace(output), "\n")
	for _, name := range jobNames {
		if name != "" {
			jobs = append(jobs, JobInfo{
				Name:        name,
				DisplayName: name,
				Buildable:   true,
				Path:        name,
				IsFolder:    strings.HasSuffix(name, "/"),
			})
		}
	}

	return jobs, nil
}

// GetJobsInFolder returns a list of jobs in the specified folder path
func (c *JenkinsClient) GetJobsInFolder(folderPath string) ([]JobInfo, error) {
	// Clean up path to ensure proper format
	folderPath = strings.Trim(folderPath, "/")

	var output string
	var err error

	// Only pass the folder path as an argument if it's not empty
	if folderPath != "" {
		folderPath += "/"
		output, err = c.execJenkinsCLI("list-jobs", folderPath)
	} else {
		output, err = c.execJenkinsCLI("list-jobs")
	}

	if err != nil {
		return nil, fmt.Errorf("failed to get jobs in folder %s: %w", folderPath, err)
	}

	var jobs []JobInfo
	jobNames := strings.Split(strings.TrimSpace(output), "\n")
	for _, name := range jobNames {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		fullPath := folderPath + name
		ji := JobInfo{
			Name:        name,
			DisplayName: name,
			Buildable:   true,
			Path:        fullPath,
		}
		jobs = append(jobs, ji)
	}

	return jobs, nil
}

// GetAllJobsRecursive recursively gets all jobs from all folders in Jenkins
func (c *JenkinsClient) GetAllJobsRecursive() ([]JobInfo, error) {
	return c.getAllJobsInPath("")
}

// getAllJobsInPath recursively collects jobs starting from the given path
func (c *JenkinsClient) getAllJobsInPath(path string) ([]JobInfo, error) {
	jobs, err := c.GetJobsInFolder(path)
	if err != nil {
		return nil, err
	}

	var allJobs []JobInfo
	allJobs = append(allJobs, jobs...)
	return allJobs, nil
}

// GetAllJobsInFolders returns all jobs recursively under the specified top-level folders
func (c *JenkinsClient) GetAllJobsInFolders(folders []string) ([]JobInfo, error) {
	var allJobs []JobInfo
	seen := make(map[string]struct{})
	for _, f := range folders {
		folderPath := strings.Trim(f, "/")
		if folderPath == "" {
			continue
		}
		subJobs, err := c.getAllJobsInPath(folderPath)
		if err != nil {
			return nil, fmt.Errorf("failed to get jobs in folder %s: %w", folderPath, err)
		}
		for _, j := range subJobs {
			if _, ok := seen[j.Path]; ok {
				continue
			}
			seen[j.Path] = struct{}{}
			allJobs = append(allJobs, j)
		}
	}
	return allJobs, nil
}

// BuildJob triggers a build for the specified job with parameters
func (c *JenkinsClient) BuildJob(jobName string, params map[string]string) error {
	args := []string{"build", jobName}

	// Add parameters if any
	if len(params) > 0 {
		for key, val := range params {
			args = append(args, "-p")
			args = append(args, fmt.Sprintf("%s=%s", key, val))
		}
	}

	_, err := c.execJenkinsCLI(args...)
	if err != nil {
		return fmt.Errorf("failed to build job: %w", err)
	}

	return nil
}

// GetConsoleOutput fetches console output for a specific job build
func (c *JenkinsClient) GetConsoleOutput(jobPath string, buildNumber string) (string, error) {
	// If no build number is specified, use "lastBuild"
	if buildNumber == "" {
		buildNumber = "lastBuild"
	}

	// Build the console command
	args := []string{"console", jobPath, buildNumber}
	output, err := c.execJenkinsCLI(args...)
	if err != nil {
		return "", fmt.Errorf("failed to get console output: %w", err)
	}

	return output, nil
}

// execJenkinsCLI executes a Jenkins CLI command and returns the output
func (c *JenkinsClient) execJenkinsCLI(args ...string) (string, error) {
	// Try cache for list-jobs only
	var cacheKey string
	useCache := len(args) > 0 && args[0] == "list-jobs"
	if useCache {
		cacheKey = strings.Join(args, "\x00")
		if out, ok := c.getFromCache(cacheKey); ok {
			log.Printf("Serving Jenkins CLI from cache: java %s", strings.Join(args, " "))
			return out, nil
		}
	}

	baseArgs := []string{
		"-jar", c.config.JenkinsJarPath,
		"-s", c.config.JenkinsURL,
		"-auth", fmt.Sprintf("%s:%s", c.config.JenkinsUser, c.config.JenkinsToken),
	}

	// Combine base arguments with command arguments
	cmdArgs := append(baseArgs, args...)

	// Log the command being executed (with sensitive auth information masked)
	logArgs := make([]string, len(cmdArgs))
	copy(logArgs, cmdArgs)
	for i := range logArgs {
		if i > 0 && logArgs[i-1] == "-auth" {
			logArgs[i] = "********" // Mask the auth token
		}
	}
	log.Printf("Executing Jenkins CLI command: java %s", strings.Join(logArgs, " "))

	cmd := exec.Command("java", cmdArgs...)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	if err != nil {
		log.Printf("Jenkins CLI command failed: %v", err)
		return "", fmt.Errorf("jenkins CLI error: %w - %s", err, stderr.String())
	}

	out := stdout.String()
	log.Printf("Jenkins CLI command completed successfully")

	// Store into cache on success for list-jobs
	if useCache {
		c.setCache(cacheKey, out)
	}

	return out, nil
}

// getFromCache returns cached output if present
func (c *JenkinsClient) getFromCache(key string) (string, bool) {
	c.cacheMu.RLock()
	defer c.cacheMu.RUnlock()
	entry, ok := c.cliCache[key]
	if !ok {
		return "", false
	}
	return entry.output, true
}

// setCache saves output in cache (eternal until manual clear)
func (c *JenkinsClient) setCache(key, output string) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	c.cliCache[key] = cliCacheEntry{output: output}
}

// ClearCache clears all cached CLI responses
func (c *JenkinsClient) ClearCache() {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()
	c.cliCache = make(map[string]cliCacheEntry)
}
