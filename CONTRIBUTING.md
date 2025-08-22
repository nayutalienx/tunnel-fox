# Contributing to Jenkins Telegram Bot

Thank you for your interest in contributing! This document provides guidelines for contributing to the project.

## Getting Started

1. Fork the repository
2. Clone your fork locally
3. Create a new branch for your feature/fix
4. Make your changes
5. Test your changes
6. Submit a pull request

## Development Setup

### Prerequisites

- Go 1.19 or later
- Docker and Docker Compose
- Telegram Bot Token (for testing)
- Jenkins instance (for integration testing)

### Local Development

1. **Clone and setup:**
```bash
git clone https://github.com/yourusername/jenkins-telegram-bot.git
cd jenkins-telegram-bot
cp .env.example .env
# Edit .env with your test configuration
```

2. **Install dependencies:**
```bash
go mod download
```

3. **Run tests:**
```bash
go test ./...
```

4. **Build and run:**
```bash
go build -o tunnel-fox ./cmd/main.go
./tunnel-fox
```

### Docker Development

```bash
docker-compose up --build
```

## Code Style

### Go Code Standards

- Follow [Go Code Review Comments](https://github.com/golang/go/wiki/CodeReviewComments)
- Use `gofmt` to format your code
- Use `golint` and `go vet` for code quality
- Write meaningful variable and function names
- Add comments for exported functions and types

### Project Structure

```
├── cmd/                 # Application entry points
├── pkg/                 # Library code
│   ├── bot/            # Telegram bot logic
│   ├── jenkins/        # Jenkins integration
│   ├── proxy/          # HTTP proxy functionality
│   ├── tunnel/         # SSH tunneling
│   └── v2ray/          # VPN functionality
├── config/             # Configuration management
└── docs/               # Documentation
```

## Testing

### Unit Tests

Write unit tests for new functionality:

```bash
go test ./pkg/...
```

### Integration Tests

For features that require external services:

1. Use test doubles/mocks when possible
2. Provide clear setup instructions
3. Use environment variables for test configuration

### Test Coverage

Aim for good test coverage, especially for:
- Core business logic
- Error handling
- Security-related code

## Pull Request Process

1. **Create a feature branch:**
```bash
git checkout -b feature/your-feature-name
```

2. **Make your changes:**
   - Follow coding standards
   - Add/update tests
   - Update documentation

3. **Commit your changes:**
```bash
git commit -m "feat: add new feature description"
```

Use conventional commit messages:
- `feat:` for new features
- `fix:` for bug fixes
- `docs:` for documentation
- `test:` for tests
- `refactor:` for refactoring
- `chore:` for maintenance

4. **Push and create PR:**
```bash
git push origin feature/your-feature-name
```

5. **PR Description:**
   - Describe what your PR does
   - Link to related issues
   - Include testing instructions
   - Add screenshots for UI changes

## Feature Guidelines

### New Commands

When adding new Telegram commands:

1. Add command handler in appropriate bot file
2. Update help text and documentation
3. Add error handling and validation
4. Include usage examples
5. Write tests

### Security Features

For security-related changes:

1. Follow security best practices
2. Avoid hardcoding credentials
3. Validate all user input
4. Add security tests
5. Document security implications

### External Integrations

When adding new service integrations:

1. Create a separate package
2. Use interfaces for testability
3. Handle authentication securely
4. Add comprehensive error handling
5. Document configuration requirements

## Documentation

### Code Documentation

- Document all exported functions and types
- Include usage examples in comments
- Keep README.md up to date
- Update API documentation

### User Documentation

- Update command lists in README
- Add configuration examples
- Include troubleshooting guides
- Provide deployment instructions

## Issue Reporting

### Bug Reports

Include:
- Clear description of the issue
- Steps to reproduce
- Expected vs actual behavior
- Environment details (OS, Go version, etc.)
- Relevant log output

### Feature Requests

Include:
- Clear use case description
- Proposed solution or approach
- Examples of similar features
- Any implementation considerations

## Review Process

### Code Review Checklist

- [ ] Code follows project standards
- [ ] Tests are included and passing
- [ ] Documentation is updated
- [ ] No hardcoded credentials
- [ ] Error handling is appropriate
- [ ] Performance impact is considered

### Review Timeline

- Initial review within 2-3 days
- Follow-up reviews within 1-2 days
- Maintainer merge after approval

## Release Process

Releases follow semantic versioning:

- **Major** (1.0.0): Breaking changes
- **Minor** (0.1.0): New features, backwards compatible
- **Patch** (0.0.1): Bug fixes, backwards compatible

## Getting Help

- Open an issue for questions
- Join discussions for feature planning
- Check existing issues and documentation first

## Community Guidelines

- Be respectful and inclusive
- Provide constructive feedback
- Help others when possible
- Follow the code of conduct

## License

By contributing, you agree that your contributions will be licensed under the MIT License.

Thank you for contributing!
