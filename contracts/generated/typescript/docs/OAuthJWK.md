
# OAuthJWK


## Properties

Name | Type
------------ | -------------
`kty` | string
`crv` | string
`x` | string
`y` | string
`kid` | string
`use` | string
`alg` | string

## Example

```typescript
import type { OAuthJWK } from ''

// TODO: Update the object below with actual values
const example = {
  "kty": null,
  "crv": null,
  "x": null,
  "y": null,
  "kid": null,
  "use": null,
  "alg": null,
} satisfies OAuthJWK

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as OAuthJWK
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


