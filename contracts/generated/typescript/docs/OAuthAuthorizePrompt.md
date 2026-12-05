
# OAuthAuthorizePrompt


## Properties

Name | Type
------------ | -------------
`client` | [OAuthClient](OAuthClient.md)
`redirectUri` | string
`scopes` | Array&lt;string&gt;
`state` | string
`codeChallenge` | string
`actorOptions` | [Array&lt;OAuthAuthorizeActorOption&gt;](OAuthAuthorizeActorOption.md)

## Example

```typescript
import type { OAuthAuthorizePrompt } from ''

// TODO: Update the object below with actual values
const example = {
  "client": null,
  "redirectUri": null,
  "scopes": null,
  "state": null,
  "codeChallenge": null,
  "actorOptions": null,
} satisfies OAuthAuthorizePrompt

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as OAuthAuthorizePrompt
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


