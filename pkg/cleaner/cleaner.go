package cleaner

import (
	"context"
	"errors"
	"strings"
	"time"

	"c7n-helper/pkg/aws"
	"c7n-helper/pkg/dto"
	"c7n-helper/pkg/log"
)

func Clean(ctx context.Context, resourceFile string, tries int, retryInterval time.Duration) error {
	logger := log.FromContext(ctx)
	logger.Info("reading resource file...")
	var report dto.PolicyReport
	if err := report.ReadFromFile(resourceFile); err != nil {
		return err
	}
	var deleteResources func(context.Context, []dto.Account, int, time.Duration) error
	switch strings.ToLower(report.Type) {
	case "eks":
		deleteResources = aws.DeleteResources
	case "ebs":
		deleteResources = aws.DeleteUnattachedVolumes
	default:
		return errors.New("unsupported resource type")
	}
	logger.Info("preparing aws clients...")
	if err := aws.InitClientsMap(ctx, report.Accounts); err != nil {
		return err
	}
	logger.Info("starting resources cleanup...")
	if err := deleteResources(ctx, report.Accounts, tries, retryInterval); err != nil {
		return err
	}
	logger.Info("finished successful")
	return nil
}
