package oracle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/entigolabs/entigo-infralib-agent/model"
	"github.com/entigolabs/entigo-infralib-agent/util"
	ocicommon "github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/objectstorage"
	"golang.org/x/sync/errgroup"
)

const (
	bucketKmsPropagationTimeout = time.Minute
	bucketKmsPropagationPoll    = 5 * time.Second
	bucketDeleteConcurrency     = 20
)

type Storage struct {
	ctx           context.Context
	client        objectstorage.ObjectStorageClient
	namespace     string
	compartmentId string
	region        string
	bucket        string
	bucketCreated *bool
	repoMetadata  *model.RepositoryMetadata
}

func NewStorage(ctx context.Context, provider ocicommon.ConfigurationProvider, region, compartmentId, bucket string) (*Storage, error) {
	client, err := objectstorage.NewObjectStorageClientWithConfigurationProvider(provider)
	if err != nil {
		return nil, err
	}
	if region != "" {
		client.SetRegion(region)
	}
	namespace, err := client.GetNamespace(ctx, objectstorage.GetNamespaceRequest{})
	if err != nil {
		return nil, fmt.Errorf("failed to get object storage namespace: %w", err)
	}
	return &Storage{
		ctx:           ctx,
		client:        client,
		namespace:     *namespace.Value,
		compartmentId: compartmentId,
		region:        region,
		bucket:        bucket,
	}, nil
}

func (s *Storage) Namespace() string {
	return s.namespace
}

func (s *Storage) CreateBucket(kms *KMS) error {
	exists, err := s.BucketExists()
	if err != nil {
		return err
	}
	if exists {
		s.bucketCreated = &exists // cache so later BucketExists calls skip the API round-trip
		s.ensureLifecycle()
		return nil
	}
	request := objectstorage.CreateBucketRequest{
		NamespaceName:    &s.namespace,
		Name:             &s.bucket,
		CompartmentId:    &s.compartmentId,
		PublicAccessType: objectstorage.CreateBucketDetailsPublicAccessTypeNopublicaccess,
		Versioning:       objectstorage.CreateBucketDetailsVersioningEnabled,
		FreeformTags:     map[string]string{model.ResourceTagKey: model.ResourceTagValue},
		KmsKeyId:         new(kms.KeyId()),
	}
	// The KMS key-access policy granted just before this call is eventually
	// consistent, so Object Storage may briefly reject the key with
	// NotAuthorizedOrFoundKmsKey. Retry until the policy propagates.
	deadline := time.Now().Add(bucketKmsPropagationTimeout)
	for {
		_, err = s.client.CreateBucket(s.ctx, request)
		if err == nil {
			break
		}
		if !isKmsKeyNotAuthorized(err) || time.Now().After(deadline) {
			return err
		}
		log.Printf("KMS key not yet authorized for Object Storage, retrying bucket %s creation\n", s.bucket)
		if err := util.Sleep(s.ctx, bucketKmsPropagationPoll); err != nil {
			return err
		}
	}
	log.Printf("Created Oracle Object Storage bucket %s\n", s.bucket)
	s.bucketCreated = new(true)
	s.ensureLifecycle()
	return nil
}

// Lifecycle of the bucket. Versioning is on, so a replaced or deleted file
// stays as a previous version until a rule removes it; without a policy that
// is for good. The plan of a run is one file per step, replaced by the next
// run, so its versions are covered by the first rule; build logs are in OCI
// Logging, not in the bucket.
const (
	// A replaced or deleted file can be brought back for this long.
	previousVersionRetentionDays = 30
	incompleteUploadDays         = 1

	// The rules the agent owns. A rule whose content changes gets a new
	// name: the names are how an existing bucket is found to be behind.
	lifecycleRulePrefix    = "infralib-"
	previousVersionRule    = lifecycleRulePrefix + "previous-versions-30d"
	incompleteUploadRule   = lifecycleRulePrefix + "incomplete-uploads-1d"
	lifecycleDelete        = "DELETE"
	lifecycleAbort         = "ABORT"
	targetPreviousVersions = "previous-object-versions"
	targetMultipartUploads = "multipart-uploads"
)

func bucketLifecycleRules() []objectstorage.ObjectLifecycleRule {
	rule := func(name, action, target string, days int64) objectstorage.ObjectLifecycleRule {
		return objectstorage.ObjectLifecycleRule{
			Name:       new(name),
			Action:     new(action),
			Target:     new(target),
			TimeAmount: new(days),
			TimeUnit:   objectstorage.ObjectLifecycleRuleTimeUnitDays,
			IsEnabled:  new(true),
		}
	}
	return []objectstorage.ObjectLifecycleRule{
		rule(previousVersionRule, lifecycleDelete, targetPreviousVersions, previousVersionRetentionDays),
		rule(incompleteUploadRule, lifecycleAbort, targetMultipartUploads, incompleteUploadDays),
	}
}

// mergeLifecycleRules adds the wanted rules to the existing ones. It returns
// false when the bucket has them all already. Rules the agent does not own
// are kept; one of the agent's that is not wanted any more is dropped.
func mergeLifecycleRules(existing, wanted []objectstorage.ObjectLifecycleRule) ([]objectstorage.ObjectLifecycleRule, bool) {
	names := map[string]bool{}
	for _, rule := range wanted {
		names[*rule.Name] = true
	}
	have := map[string]bool{}
	changed := false
	var merged []objectstorage.ObjectLifecycleRule
	for _, rule := range existing {
		name := ""
		if rule.Name != nil {
			name = *rule.Name
		}
		if strings.HasPrefix(name, lifecycleRulePrefix) && !names[name] {
			changed = true
			continue
		}
		have[name] = true
		merged = append(merged, rule)
	}
	for _, rule := range wanted {
		if !have[*rule.Name] {
			changed = true
			merged = append(merged, rule)
		}
	}
	return merged, changed
}

// ensureLifecycle brings the lifecycle policy of the bucket up to date. A
// failure leaves the bucket as it was, which is no reason to fail the run:
// a run without the right to manage policies cannot give the Object Storage
// service its grant, and the service refuses the policy until it has it.
func (s *Storage) ensureLifecycle() {
	var existing []objectstorage.ObjectLifecycleRule
	current, err := s.client.GetObjectLifecyclePolicy(s.ctx, objectstorage.GetObjectLifecyclePolicyRequest{
		NamespaceName: &s.namespace,
		BucketName:    &s.bucket,
	})
	if err == nil {
		existing = current.Items
	} else if !isNotFound(err) {
		log.Printf("Could not read the lifecycle policy of bucket %s, leaving it as it is (%s)\n", s.bucket, errSummary(err))
		return
	}
	rules, changed := mergeLifecycleRules(existing, bucketLifecycleRules())
	if !changed {
		return
	}
	_, err = s.client.PutObjectLifecyclePolicy(s.ctx, objectstorage.PutObjectLifecyclePolicyRequest{
		NamespaceName:                   &s.namespace,
		BucketName:                      &s.bucket,
		PutObjectLifecyclePolicyDetails: objectstorage.PutObjectLifecyclePolicyDetails{Items: rules},
	})
	if err != nil {
		log.Printf("Could not set the lifecycle policy of bucket %s; old file versions are kept until a run "+
			"with policy permissions has granted the Object Storage service access to the bucket (%s)\n", s.bucket, errSummary(err))
		return
	}
	log.Printf("Updated the lifecycle policy of bucket %s\n", s.bucket)
}

func (s *Storage) BucketExists() (bool, error) {
	if s.bucketCreated != nil {
		return *s.bucketCreated, nil
	}
	_, err := s.client.GetBucket(s.ctx, objectstorage.GetBucketRequest{
		NamespaceName: &s.namespace,
		BucketName:    &s.bucket,
	})
	if err == nil {
		return true, nil
	}
	if isNotFound(err) {
		return false, nil
	}
	return false, err
}

func (s *Storage) GetRepoMetadata() (*model.RepositoryMetadata, error) {
	if s.repoMetadata != nil {
		return s.repoMetadata, nil
	}
	metadata := &model.RepositoryMetadata{
		Name: s.bucket,
		URL:  s.bucket,
	}
	exists, err := s.BucketExists()
	if err != nil {
		// Exclusion for the Delete command, other processes should cause an error due to an unusable bucket.
		if isConflict(err, "KmsKeyDisabled") {
			return metadata, nil
		}
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	s.repoMetadata = metadata
	return s.repoMetadata, nil
}

func (s *Storage) PutFile(file string, content []byte) error {
	length := int64(len(content))
	_, err := s.client.PutObject(s.ctx, objectstorage.PutObjectRequest{
		NamespaceName: &s.namespace,
		BucketName:    &s.bucket,
		ObjectName:    &file,
		ContentLength: &length,
		PutObjectBody: io.NopCloser(bytes.NewReader(content)),
	})
	if err != nil {
		return fmt.Errorf("failed to put object %s: %w", file, err)
	}
	return nil
}

func (s *Storage) GetFile(file string) ([]byte, error) {
	response, err := s.client.GetObject(s.ctx, objectstorage.GetObjectRequest{
		NamespaceName: &s.namespace,
		BucketName:    &s.bucket,
		ObjectName:    &file,
	})
	if err != nil {
		if isNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = response.Content.Close() }()
	return io.ReadAll(response.Content)
}

func (s *Storage) DeleteFile(file string) error {
	return s.deleteFile(s.ctx, file)
}

func (s *Storage) DeleteFiles(files []string) error {
	group, ctx := errgroup.WithContext(s.ctx)
	group.SetLimit(bucketDeleteConcurrency)
	for _, file := range files {
		group.Go(func() error {
			return s.deleteFile(ctx, file)
		})
	}
	return group.Wait()
}

func (s *Storage) deleteFile(ctx context.Context, file string) error {
	_, err := s.client.DeleteObject(ctx, objectstorage.DeleteObjectRequest{
		NamespaceName: &s.namespace,
		BucketName:    &s.bucket,
		ObjectName:    &file,
	})
	if err != nil && !isNotFound(err) {
		return err
	}
	return nil
}

func (s *Storage) CheckFolderExists(folder string) (bool, error) {
	if !strings.HasSuffix(folder, "/") {
		folder = folder + "/" // anchor to the folder so "foo" can't match "foobar/"
	}
	limit := 1
	response, err := s.client.ListObjects(s.ctx, objectstorage.ListObjectsRequest{
		NamespaceName: &s.namespace,
		BucketName:    &s.bucket,
		Prefix:        &folder,
		Limit:         &limit,
	})
	if err != nil {
		return false, err
	}
	return len(response.Objects) > 0, nil
}

func (s *Storage) ListFolderFiles(folder string) ([]string, error) {
	if !strings.HasSuffix(folder, "/") {
		folder = folder + "/"
	}
	return s.listObjects(folder, "")
}

func (s *Storage) ListFolderFilesWithExclude(folder string, excludeFolders model.Set[string]) ([]string, error) {
	if !strings.HasSuffix(folder, "/") {
		folder = folder + "/"
	}
	files, err := s.listObjects(folder, "/")
	if err != nil {
		return nil, err
	}
	prefixes, err := s.listPrefixes(folder)
	if err != nil {
		return nil, err
	}
	for _, prefix := range prefixes {
		if excludeFolders.Contains(strings.TrimSuffix(strings.TrimPrefix(prefix, folder), "/")) {
			continue
		}
		subFiles, err := s.ListFolderFiles(prefix)
		if err != nil {
			return nil, err
		}
		files = append(files, subFiles...)
	}
	return files, nil
}

func (s *Storage) listObjects(prefix, delimiter string) ([]string, error) {
	var files []string
	var start *string
	for {
		request := objectstorage.ListObjectsRequest{
			NamespaceName: &s.namespace,
			BucketName:    &s.bucket,
			Prefix:        &prefix,
			Start:         start,
		}
		if delimiter != "" {
			request.Delimiter = &delimiter
		}
		response, err := s.client.ListObjects(s.ctx, request)
		if err != nil {
			return nil, err
		}
		for _, object := range response.Objects {
			files = append(files, *object.Name)
		}
		if response.NextStartWith == nil {
			break
		}
		start = response.NextStartWith
	}
	return files, nil
}

func (s *Storage) listPrefixes(prefix string) ([]string, error) {
	delimiter := "/"
	response, err := s.client.ListObjects(s.ctx, objectstorage.ListObjectsRequest{
		NamespaceName: &s.namespace,
		BucketName:    &s.bucket,
		Prefix:        &prefix,
		Delimiter:     &delimiter,
	})
	if err != nil {
		return nil, err
	}
	return response.Prefixes, nil
}

func (s *Storage) Delete() error {
	exists, err := s.BucketExists()
	if err != nil {
		if isConflict(err, "KmsKeyDisabled") {
			exists = true
		} else {
			return err
		}
	}
	if !exists {
		return nil
	}
	log.Printf("Emptying bucket %s...\n", s.bucket)
	// In-progress multipart uploads (OpenTofu writes large state via multipart) keep
	// the bucket non-empty even after every object version is gone, so abort them too.
	if err = s.abortMultipartUploads(); err != nil {
		return err
	}
	if err = s.deleteAllVersions(); err != nil {
		return err
	}
	_, err = s.client.DeleteBucket(s.ctx, objectstorage.DeleteBucketRequest{
		NamespaceName: &s.namespace,
		BucketName:    &s.bucket,
	})
	if err == nil {
		log.Printf("Deleted Oracle Object Storage bucket %s\n", s.bucket)
	}
	return err
}

func (s *Storage) deleteAllVersions() error {
	group, ctx := errgroup.WithContext(s.ctx)
	group.SetLimit(bucketDeleteConcurrency)
	var page *string
	for {
		response, err := s.client.ListObjectVersions(ctx, objectstorage.ListObjectVersionsRequest{
			NamespaceName: &s.namespace,
			BucketName:    &s.bucket,
			Page:          page,
		})
		if err != nil {
			_ = group.Wait()
			return err
		}
		for _, version := range response.Items {
			group.Go(func() error {
				_, err := s.client.DeleteObject(ctx, objectstorage.DeleteObjectRequest{
					NamespaceName: &s.namespace,
					BucketName:    &s.bucket,
					ObjectName:    version.Name,
					VersionId:     version.VersionId,
				})
				if err != nil && !isNotFound(err) {
					return err
				}
				return nil
			})
		}
		if response.OpcNextPage == nil {
			break
		}
		page = response.OpcNextPage
	}
	return group.Wait()
}

func (s *Storage) abortMultipartUploads() error {
	var page *string
	for {
		response, err := s.client.ListMultipartUploads(s.ctx, objectstorage.ListMultipartUploadsRequest{
			NamespaceName: &s.namespace,
			BucketName:    &s.bucket,
			Page:          page,
		})
		if err != nil {
			return err
		}
		for _, upload := range response.Items {
			_, err = s.client.AbortMultipartUpload(s.ctx, objectstorage.AbortMultipartUploadRequest{
				NamespaceName: &s.namespace,
				BucketName:    &s.bucket,
				ObjectName:    upload.Object,
				UploadId:      upload.UploadId,
			})
			if err != nil && !isNotFound(err) {
				return err
			}
		}
		if response.OpcNextPage == nil {
			break
		}
		page = response.OpcNextPage
	}
	return nil
}

// asServiceError extracts an OCI ServiceError from anywhere in the error chain.
// Unlike ocicommon.IsServiceError (a bare type assertion), errors.As walks past
// fmt.Errorf wrapping, so the predicates below never miss a wrapped service code.
func asServiceError(err error) (ocicommon.ServiceError, bool) {
	var failure ocicommon.ServiceError
	if errors.As(err, &failure) {
		return failure, true
	}
	return nil, false
}

// errSummary condenses an error to a single line for logging: OCI SDK errors
// stringify to a ~10-line block, so for a ServiceError keep just code and message.
func errSummary(err error) string {
	if failure, ok := asServiceError(err); ok {
		return fmt.Sprintf("%s: %s", failure.GetCode(), strings.TrimSpace(failure.GetMessage()))
	}
	return err.Error()
}

func isNotFound(err error) bool {
	failure, ok := asServiceError(err)
	return ok && failure.GetHTTPStatusCode() == http.StatusNotFound
}

func isKmsKeyNotAuthorized(err error) bool {
	failure, ok := asServiceError(err)
	return ok && failure.GetCode() == "NotAuthorizedOrFoundKmsKey"
}

// isNotAuthorized reports OCI's authorization failure (missing permission or a
// resource scoped away). Other codes (throttling, service faults) must propagate.
func isNotAuthorized(err error) bool {
	failure, ok := asServiceError(err)
	return ok && failure.GetCode() == "NotAuthorizedOrNotFound"
}

func isConflict(err error, code string) bool {
	failure, ok := asServiceError(err)
	return ok && failure.GetHTTPStatusCode() == http.StatusConflict && failure.GetCode() == code
}

// isConflictStatus reports any 409, regardless of the specific code — used where the
// concrete code is irrelevant (e.g. a resource already exists from a concurrent bootstrap
// and the find-or-create just needs to fall back to it).
func isConflictStatus(err error) bool {
	failure, ok := asServiceError(err)
	return ok && failure.GetHTTPStatusCode() == http.StatusConflict
}

// isTransactionConflict reports OCI's optimistic-locking failure: a 409 raised when
// concurrent writes to one parent (e.g. CreateBuildPipeline calls on one DevOps
// project) overlap. Transient — the loser retries, unlike an already-exists conflict.
func isTransactionConflict(err error) bool {
	failure, ok := asServiceError(err)
	return ok && failure.GetHTTPStatusCode() == http.StatusConflict &&
		strings.Contains(strings.ToLower(failure.GetMessage()), "transaction conflict")
}
