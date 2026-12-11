package aws

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"c7n-helper/pkg/date"
	"c7n-helper/pkg/dto"
	"c7n-helper/pkg/log"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/hashicorp/go-multierror"
	"go.uber.org/multierr"
)

// volumeIdFilterChunk caps the number of values per EC2 filter in one request.
const volumeIdFilterChunk = 200

// ParseEBS parses a C7N `aws.ebs` report. The resource name is the volume ID,
// which is what DeleteUnattachedVolumes uses to find the volume.
func ParseEBS(region string, content []byte) ([]dto.Resource, error) {
	var volumes []struct {
		VolumeId   string     `json:"VolumeId"`
		CreateTime time.Time  `json:"CreateTime"`
		Tags       []keyValue `json:"Tags"`
	}
	if err := json.Unmarshal(content, &volumes); err != nil {
		return nil, err
	}
	result := make([]dto.Resource, 0, len(volumes))
	for _, volume := range volumes {
		owner, expiry := "", ""
		for _, tag := range volume.Tags {
			switch strings.ToLower(tag.Key) {
			case "owner":
				owner = tag.Value
			case "expiry":
				expiry = tag.Value
			}
		}
		result = append(result, dto.Resource{
			Name:     volume.VolumeId,
			Location: region,
			Owner:    owner,
			Created:  volume.CreateTime,
			Expiry:   date.ParseOrDefault(expiry, time.Now()),
		})
	}
	return result, nil
}

// DeleteUnattachedVolumes deletes the EBS volumes listed in the resource file.
// Before deleting, each volume is checked again: it is deleted only if it still
// exists and is still unattached (status "available"). Volumes attached since
// the report was made are skipped.
func DeleteUnattachedVolumes(ctx context.Context, accounts []dto.Account, tries int, retryInterval time.Duration) error {
	// Group volume IDs per account:region so each group uses one client.
	idsByKey := map[string][]string{}
	for _, account := range accounts {
		for _, resource := range account.Resources {
			key := clientKey(account.Name, resource.Location)
			idsByKey[key] = append(idsByKey[key], resource.Name)
		}
	}
	wg := multierror.Group{}
	for key, ids := range idsByKey {
		cls := clientsMap[key]
		wg.Go(func() error {
			ctx, logger := log.UpdateContext(ctx, "account:region", key)
			var err error
			for try := 1; try <= tries; try++ {
				if try > 1 {
					logger.Warnf("delete failed, will retry after sleep: %s", err.Error())
					time.Sleep(retryInterval)
				}
				logger.Infof("listing unattached ebs volumes [attempt: %d]", try)
				var volumes []types.Volume
				if volumes, err = listAvailableVolumesByIds(ctx, cls.EC2, ids); err != nil {
					continue
				}
				logger.Infof("deleting unattached ebs volumes: %d of %d listed", len(volumes), len(ids))
				if err = deleteVolumes(ctx, cls.EC2, volumes); err == nil {
					break
				}
			}
			return err
		})
	}
	return wg.Wait().ErrorOrNil()
}

// listAvailableVolumesByIds returns the volumes from ids that still exist and
// are unattached. A filter on volume-id is used instead of VolumeIds so that
// volumes deleted in the meantime are skipped instead of failing the request.
func listAvailableVolumesByIds(ctx context.Context, client *ec2.Client, ids []string) ([]types.Volume, error) {
	var volumes []types.Volume
	for start := 0; start < len(ids); start += volumeIdFilterChunk {
		end := min(start+volumeIdFilterChunk, len(ids))
		paginator := ec2.NewDescribeVolumesPaginator(client, &ec2.DescribeVolumesInput{
			Filters: []types.Filter{
				{
					Name:   aws.String("volume-id"),
					Values: ids[start:end],
				},
				{
					Name:   aws.String("status"),
					Values: []string{string(types.VolumeStateAvailable)},
				},
			},
		})
		for paginator.HasMorePages() {
			output, err := paginator.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			volumes = append(volumes, output.Volumes...)
		}
	}
	return volumes, nil
}

// deleteVolumes deletes the given EBS volumes.
func deleteVolumes(ctx context.Context, client *ec2.Client, volumes []types.Volume) (errs error) {
	for _, volume := range volumes {
		if volume.VolumeId == nil {
			continue
		}
		_, err := client.DeleteVolume(ctx, &ec2.DeleteVolumeInput{
			VolumeId: volume.VolumeId,
		})
		errs = multierr.Append(errs, err)
	}
	return
}

// listAvailableVolumes lists EBS volumes belonging to the cluster that are not
// attached to any instance (status "available").
//
// EBS volumes are not VPC-scoped, so they are matched by the cluster tags set by
// the Kubernetes in-tree provisioner and the EBS CSI driver:
//   - kubernetes.io/cluster/<cluster-name> (any value, usually "owned")
//   - KubernetesCluster=<cluster-name> (legacy)
//
// EC2 filters with different names are ANDed, so each tag is queried separately
// and the results are de-duplicated by volume ID.
func listAvailableVolumes(ctx context.Context, client *ec2.Client, clusterName string) ([]types.Volume, error) {
	tagFilters := []types.Filter{
		{
			Name:   aws.String("tag-key"),
			Values: []string{"kubernetes.io/cluster/" + clusterName},
		},
		{
			Name:   aws.String("tag:KubernetesCluster"),
			Values: []string{clusterName},
		},
	}
	seen := map[string]struct{}{}
	var volumes []types.Volume
	for _, tagFilter := range tagFilters {
		paginator := ec2.NewDescribeVolumesPaginator(client, &ec2.DescribeVolumesInput{
			Filters: []types.Filter{
				tagFilter,
				{
					Name:   aws.String("status"),
					Values: []string{string(types.VolumeStateAvailable)},
				},
			},
		})
		for paginator.HasMorePages() {
			output, err := paginator.NextPage(ctx)
			if err != nil {
				return nil, err
			}
			for _, volume := range output.Volumes {
				id := aws.ToString(volume.VolumeId)
				if _, ok := seen[id]; ok {
					continue
				}
				seen[id] = struct{}{}
				volumes = append(volumes, volume)
			}
		}
	}
	return volumes, nil
}
