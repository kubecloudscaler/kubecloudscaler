package resources

import "github.com/kubecloudscaler/kubecloudscaler/api/common"

var resourceAliases = map[string]string{
	"horizontalpodautoscalers": string(common.ResourceHPA),
}

func canonicalResourceName(name string) string {
	if canonical, ok := resourceAliases[name]; ok {
		return canonical
	}
	return name
}
