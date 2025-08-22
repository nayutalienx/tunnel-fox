# Security Policy

## Supported Versions

We actively support the following versions with security updates:

| Version | Supported          |
| ------- | ------------------ |
| latest  | :white_check_mark: |
| main    | :white_check_mark: |

## Reporting a Vulnerability

If you discover a security vulnerability, please follow these steps:

1. **Do NOT** open a public issue
2. Email the security team at security@tunnel-fox.example.com
3. Include as much information as possible:
   - Description of the vulnerability
   - Steps to reproduce
   - Potential impact
   - Suggested fix (if any)

## Security Best Practices

### Configuration Security

- **Never commit sensitive data** like tokens, passwords, or API keys
- Use environment variables for all configuration
- Regularly rotate API tokens and passwords
- Use strong, unique passwords for all services

### Deployment Security

- Run containers with non-root users
- Use read-only file systems where possible
- Limit network access with firewalls
- Enable logging and monitoring
- Keep dependencies updated

### Bot Security

- Restrict bot access to authorized users only
- Use HTTPS for all external communications
- Validate all input from users
- Implement rate limiting
- Monitor for suspicious activity

### SSH Security

- Use SSH key authentication instead of passwords
- Disable root login via SSH
- Use strong SSH key passphrases
- Regularly rotate SSH keys
- Monitor SSH access logs

### VPN Security

- Use strong encryption protocols (VLESS + Reality)
- Regularly update V2Ray/Xray core
- Monitor VPN usage and connections
- Use unique keys for each deployment

## Security Features

- Environment variable configuration
- User authentication and authorization
- Secure token handling
- HTTPS/TLS encryption
- Input validation and sanitization
- Comprehensive logging
- Health checks and monitoring

## Vulnerability Response

We take security seriously and will:

1. Acknowledge receipt within 24 hours
2. Investigate and validate the report
3. Develop and test a fix
4. Release a security update
5. Publicly disclose after fix is available

## Security Updates

Security updates will be released as:
- Patch versions for minor issues
- Minor versions for moderate issues
- Major versions for critical issues

Subscribe to releases to get notified of security updates.

## Contact

For security-related questions or concerns:
- Email: security@tunnel-fox.example.com
- Create a private security advisory on GitHub
