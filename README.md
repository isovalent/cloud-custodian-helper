# c7n-helper

The tool helps to work with Cloud Custodian generated reports.

## Installation

To install the latest `c7n-helper` release run:

```console
$ go install github.com/isovalent/cloud-custodian-helper@latest
```

## Lint

To lint `c7n-helper` sources please run the following locally:

```console
$ make lint
```

## Build

To build `c7n-helper` from source please run the following locally:

```console
$ make build
```

## Usage

* Help:

```console
$ c7n-helper --help
```

* Parse C7N output directory into JSON file:

```console
$ c7n-helper parse -d <c7n-report-dir> -p <c7n-policy-name> -t <resource-type> -r <resource-file>
```

* Send Slack notification:

Uses `owner` resource tag that can be:
 * Email
 * Slack display name (` ` or `.` characters can be replaced with `-`, relevant for GCP label)
 * Slack real name (` ` or `.` characters can be replaced with `-`, relevant for GCP label)
 * Slack last name
 * Slack user ID (can be in lower case, relevant for GCP label)
 * Slack channel ID (can be in lower case, relevant for GCP label)

If `owner` resource tag is empty or invalid slack notification will be sent to the default Slack channel.

```console
$ c7n-helper slack -r <resource-file> \
                   -a <slack-auth-token> \
                   -c <default-slack-channel-id> \
                   -t "<message-title>"
```

* Clean resources:

```console
$ c7n-helper clean -r <resource-file>
```

Supported resource types: `eks` and `ebs`.

  * `eks`: deletes the EKS cluster together with its VPC and related resources
  * `ebs`: deletes the EBS volumes from given list. Each volume is checked again before deletion and skipped if it was attached since the report was made.

`CreateTime` is the age of the volume, not how long it has been unattached, so a grace period needs a tag that records when each volume was detached. Example C7N policies, run on a schedule, to set and clear that tag:

```yaml
policies:
  - name: ebs-tag-unattached
    resource: aws.ebs
    filters:
      - State: available
      - tag:c7n:unattached-since: absent
    actions:
      - type: tag
        tags:
          c7n:unattached-since: '{now}'

  - name: ebs-untag-attached
    resource: aws.ebs
    filters:
      - State: in-use
      - tag:c7n:unattached-since: present
    actions:
      - type: remove-tag
        tags: [ "c7n:unattached-since" ]
```

Example C7N policy for finding volumes unattached for more than 7 days:

```yaml
policies:
  - name: ebs-unattached
    resource: aws.ebs
    filters:
      - State: available
      - tag:c7n:unattached-since: present
      - type: value
        key: tag:c7n:unattached-since
        value_type: age
        op: greater-than
        value: 7
```

```console
$ c7n-helper parse -d <c7n-report-dir> -p ebs-unattached -t ebs -r ebs.json
$ c7n-helper clean -r ebs.json
```

## License

Apache-2.0
