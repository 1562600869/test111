package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"html/template"
	"io"
	"math/rand"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type HeaderMatch struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type BodyMatch struct {
	Field string      `json:"field"`
	Value interface{} `json:"value"`
}

type ResponseConfig struct {
	StatusCode int               `json:"statusCode"`
	Headers    map[string]string `json:"headers"`
	Body       interface{}       `json:"body"`
}

type DelayConfig struct {
	MinMs int `json:"minMs"`
	MaxMs int `json:"maxMs"`
}

type MockRule struct {
	ID          string            `json:"id"`
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Headers     []HeaderMatch     `json:"headers"`
	Body        []BodyMatch       `json:"body"`
	Response    ResponseConfig    `json:"response"`
	Delay       DelayConfig       `json:"delay"`
	Description string            `json:"description"`
	pathRegex   *regexp.Regexp
	pathParams  []string
	priority    int
}

type CallRecord struct {
	ID          int       `json:"id"`
	Timestamp   time.Time `json:"timestamp"`
	Method      string    `json:"method"`
	Path        string    `json:"path"`
	MatchedRule string    `json:"matchedRule"`
	ResponseMs  int64     `json:"responseMs"`
}

type Config struct {
	Rules []MockRule `json:"rules"`
}

type TemplateData struct {
	Path       string
	PathParam  map[string]string
	QueryParam map[string][]string
	Header     map[string][]string
	Body       map[string]interface{}
}

var (
	configPath string
	port       string
	rules      []MockRule
	records    []CallRecord
	recordID   int
	mu         sync.RWMutex
	configMod  time.Time
)

func main() {
	flag.StringVar(&configPath, "config", "rules.json", "Path to configuration file")
	flag.StringVar(&port, "port", "8088", "Server port")
	flag.Parse()

	if err := loadConfig(); err != nil {
		fmt.Printf("Error loading config: %v\n", err)
		os.Exit(1)
	}

	go watchConfig()

	http.HandleFunc("/", handleRequest)

	fmt.Printf("Mock server starting on port %s...\n", port)
	if err := http.ListenAndServe(":"+port, nil); err != nil {
		fmt.Printf("Server error: %v\n", err)
		os.Exit(1)
	}
}

func loadConfig() error {
	mu.Lock()
	defer mu.Unlock()

	data, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}

	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return err
	}

	for i := range config.Rules {
		if err := compilePathPattern(&config.Rules[i]); err != nil {
			return fmt.Errorf("invalid path pattern '%s': %v", config.Rules[i].Path, err)
		}
	}

	sortRulesByPriority(config.Rules)
	rules = config.Rules

	stat, err := os.Stat(configPath)
	if err == nil {
		configMod = stat.ModTime()
	}

	fmt.Printf("Loaded %d rules\n", len(rules))
	return nil
}

func reloadConfig() {
	time.Sleep(200 * time.Millisecond)

	data, err := os.ReadFile(configPath)
	if err != nil {
		fmt.Printf("Error reading config: %v, keeping old rules\n", err)
		return
	}

	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		fmt.Printf("Error parsing config: %v, keeping old rules\n", err)
		return
	}

	for i := range config.Rules {
		if err := compilePathPattern(&config.Rules[i]); err != nil {
			fmt.Printf("Invalid path pattern '%s': %v, keeping old rules\n", config.Rules[i].Path, err)
			return
		}
	}

	sortRulesByPriority(config.Rules)

	mu.Lock()
	rules = config.Rules
	stat, err := os.Stat(configPath)
	if err == nil {
		configMod = stat.ModTime()
	}
	mu.Unlock()

	fmt.Printf("Reloaded %d rules\n", len(rules))
}

func compilePathPattern(rule *MockRule) error {
	parts := strings.Split(rule.Path, "/")
	var regexParts []string
	var params []string
	hasWildcard := false
	hasParam := false

	for _, part := range parts {
		if part == "" {
			continue
		}
		if strings.HasPrefix(part, ":") {
			params = append(params, part[1:])
			regexParts = append(regexParts, "([^/]+)")
			hasParam = true
		} else if part == "*" {
			regexParts = append(regexParts, ".*")
			hasWildcard = true
		} else {
			regexParts = append(regexParts, regexp.QuoteMeta(part))
		}
	}

	regexStr := "^/" + strings.Join(regexParts, "/") + "$"
	regex, err := regexp.Compile(regexStr)
	if err != nil {
		return err
	}

	rule.pathRegex = regex
	rule.pathParams = params

	if hasWildcard {
		rule.priority = 2
	} else if hasParam {
		rule.priority = 1
	} else {
		rule.priority = 0
	}

	return nil
}

func sortRulesByPriority(rules []MockRule) {
	sort.SliceStable(rules, func(i, j int) bool {
		return rules[i].priority < rules[j].priority
	})
}

func watchConfig() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		stat, err := os.Stat(configPath)
		if err != nil {
			continue
		}
		mu.RLock()
		lastMod := configMod
		mu.RUnlock()

		if stat.ModTime().After(lastMod) {
			fmt.Println("Config changed, reloading...")
			go reloadConfig()
		}
	}
}

func handleRequest(w http.ResponseWriter, r *http.Request) {
	startTime := time.Now()

	if strings.HasPrefix(r.URL.Path, "/mock/") {
		handleManagement(w, r)
		return
	}

	rule, pathParams := findMatchingRule(r)

	var matchedRuleID string
	if rule != nil {
		matchedRuleID = rule.ID
		applyDelay(rule.Delay)
		applyResponse(w, r, rule, pathParams)
	} else {
		http.Error(w, "No matching rule found", http.StatusNotFound)
	}

	responseMs := time.Since(startTime).Milliseconds()
	recordCall(r, matchedRuleID, responseMs)
}

func handleManagement(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/mock/rules":
		handleGetRules(w, r)
	case "/mock/records":
		handleGetRecords(w, r)
	case "/mock/reset":
		handleResetRecords(w, r)
	default:
		http.Error(w, "Not found", http.StatusNotFound)
	}
}

func handleGetRules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	mu.RLock()
	defer mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"rules": rules,
		"count": len(rules),
	})
}

func handleGetRecords(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	mu.RLock()
	defer mu.RUnlock()

	pathFilter := r.URL.Query().Get("path")
	var filtered []CallRecord
	for _, rec := range records {
		if pathFilter == "" || strings.Contains(rec.Path, pathFilter) {
			filtered = append(filtered, rec)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"records": filtered,
		"count":   len(filtered),
	})
}

func handleResetRecords(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	mu.Lock()
	records = nil
	mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok", "message": "Records cleared"})
}

func findMatchingRule(r *http.Request) (*MockRule, map[string]string) {
	mu.RLock()
	defer mu.RUnlock()

	bodyBytes, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))

	var bodyMap map[string]interface{}
	if len(bodyBytes) > 0 {
		json.Unmarshal(bodyBytes, &bodyMap)
	}

	for _, rule := range rules {
		if !matchMethod(r.Method, rule.Method) {
			continue
		}

		pathParams, ok := matchPath(r.URL.Path, &rule)
		if !ok {
			continue
		}

		if !matchHeaders(r.Header, rule.Headers) {
			continue
		}

		if !matchBody(bodyMap, rule.Body) {
			continue
		}

		return &rule, pathParams
	}

	return nil, nil
}

func matchMethod(requestMethod, ruleMethod string) bool {
	if ruleMethod == "" || ruleMethod == "*" {
		return true
	}
	return strings.EqualFold(requestMethod, ruleMethod)
}

func matchPath(requestPath string, rule *MockRule) (map[string]string, bool) {
	if rule.pathRegex == nil {
		return nil, false
	}

	matches := rule.pathRegex.FindStringSubmatch(requestPath)
	if matches == nil {
		return nil, false
	}

	params := make(map[string]string)
	for i, paramName := range rule.pathParams {
		if i+1 < len(matches) {
			params[paramName] = matches[i+1]
		}
	}

	return params, true
}

func matchHeaders(requestHeaders http.Header, ruleHeaders []HeaderMatch) bool {
	for _, h := range ruleHeaders {
		reqValue := requestHeaders.Get(h.Name)
		if reqValue == "" || !strings.Contains(reqValue, h.Value) {
			return false
		}
	}
	return true
}

func matchBody(requestBody map[string]interface{}, ruleBody []BodyMatch) bool {
	for _, b := range ruleBody {
		reqValue, exists := getNestedField(requestBody, b.Field)
		if !exists {
			return false
		}
		if !deepEqual(reqValue, b.Value) {
			return false
		}
	}
	return true
}

func getNestedField(obj map[string]interface{}, path string) (interface{}, bool) {
	parts := strings.Split(path, ".")
	current := obj

	for i, part := range parts {
		if i == len(parts)-1 {
			val, ok := current[part]
			return val, ok
		}
		next, ok := current[part].(map[string]interface{})
		if !ok {
			return nil, false
		}
		current = next
	}
	return nil, false
}

func deepEqual(a, b interface{}) bool {
	aJSON, _ := json.Marshal(a)
	bJSON, _ := json.Marshal(b)
	return string(aJSON) == string(bJSON)
}

func applyDelay(delay DelayConfig) {
	if delay.MinMs <= 0 && delay.MaxMs <= 0 {
		return
	}

	min := delay.MinMs
	max := delay.MaxMs
	if max <= min {
		max = min + 1
	}

	delayMs := rand.Intn(max-min) + min
	time.Sleep(time.Duration(delayMs) * time.Millisecond)
}

func applyResponse(w http.ResponseWriter, r *http.Request, rule *MockRule, pathParams map[string]string) {
	for key, value := range rule.Response.Headers {
		w.Header().Set(key, value)
	}

	statusCode := rule.Response.StatusCode
	if statusCode == 0 {
		statusCode = http.StatusOK
	}
	w.WriteHeader(statusCode)

	if rule.Response.Body == nil {
		return
	}

	bodyBytes, _ := json.Marshal(rule.Response.Body)
	bodyStr := string(bodyBytes)

	queryParams := make(map[string][]string)
	for k, v := range r.URL.Query() {
		queryParams[k] = v
	}

	headers := make(map[string][]string)
	for k, v := range r.Header {
		headers[k] = v
	}

	var bodyMap map[string]interface{}
	bodyBytesForTemplate, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewBuffer(bodyBytesForTemplate))
	if len(bodyBytesForTemplate) > 0 {
		json.Unmarshal(bodyBytesForTemplate, &bodyMap)
	}

	data := TemplateData{
		Path:       r.URL.Path,
		PathParam:  pathParams,
		QueryParam: queryParams,
		Header:     headers,
		Body:       bodyMap,
	}

	tmpl, err := template.New("response").Parse(bodyStr)
	if err == nil {
		var buf bytes.Buffer
		if err := tmpl.Execute(&buf, data); err == nil {
			bodyStr = buf.String()
		}
	}

	w.Write([]byte(bodyStr))
}

func recordCall(r *http.Request, matchedRuleID string, responseMs int64) {
	mu.Lock()
	defer mu.Unlock()

	recordID++
	record := CallRecord{
		ID:          recordID,
		Timestamp:   time.Now(),
		Method:      r.Method,
		Path:        r.URL.Path,
		MatchedRule: matchedRuleID,
		ResponseMs:  responseMs,
	}
	records = append(records, record)
}
