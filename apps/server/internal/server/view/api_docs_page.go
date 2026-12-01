package view

import "bytes"

const apiDocsQuickStart = `API="${BUGODOC_URL%/}/api/v1"

curl --fail-with-body "$API/spaces" \
  -H "Authorization: Bearer $BUGODOC_API_KEY"`

type apiDocsPageData struct {
	KeyManagementURL string
	QuickStart       string
	Groups           []APIDocsGroup
}

// RenderAPIDocsPage renders the public reference independently of the viewer's session.
func RenderAPIDocsPage(keyManagementURL string) ([]byte, error) {
	data := apiDocsPageData{
		KeyManagementURL: keyManagementURL,
		QuickStart:       apiDocsQuickStart,
		Groups:           documentAPIDocsGroups(),
	}
	var buffer bytes.Buffer
	if err := homepageTemplates.ExecuteTemplate(&buffer, "api_docs.tmpl", data); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
